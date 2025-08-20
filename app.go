package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"radio-browser-proxy-server/config"
)

type CachedResponse struct {
	StatusCode int
	Header     http.Header
	Body       []byte
	Timestamp  time.Time
}

type CacheManager struct {
	mu        sync.RWMutex
	responses map[string]CachedResponse
	hits      map[string][]time.Time // request timestamps per path
	ttl       time.Duration
	maxItems  int
	order     []string // keep insertion order for eviction
}

func NewCacheManager(ttl time.Duration, maxItems int) *CacheManager {
	return &CacheManager{
		responses: make(map[string]CachedResponse),
		hits:      make(map[string][]time.Time),
		ttl:       ttl,
		maxItems:  maxItems,
	}
}

func (cm *CacheManager) RecordHit(path string) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	now := time.Now()
	cm.hits[path] = append(cm.hits[path], now)

	// cleanup old hits (> ttl)
	cutoff := now.Add(-cm.ttl)
	var filtered []time.Time
	for _, t := range cm.hits[path] {
		if t.After(cutoff) {
			filtered = append(filtered, t)
		}
	}
	cm.hits[path] = filtered
}

func (cm *CacheManager) ShouldCache(path string) bool {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return len(cm.hits[path]) >= 5
}

func (cm *CacheManager) Get(path string) (CachedResponse, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	resp, ok := cm.responses[path]
	if !ok {
		return CachedResponse{}, false
	}
	if time.Since(resp.Timestamp) > cm.ttl {
		return CachedResponse{}, false
	}
	return resp, true
}

func (cm *CacheManager) Set(path string, resp *http.Response) {
	// Read and store the body
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return
	}
	// Restore body so proxy can continue streaming
	resp.Body = io.NopCloser(strings.NewReader(string(body)))

	cm.mu.Lock()
	defer cm.mu.Unlock()

	// Evict oldest if full
	if len(cm.responses) >= cm.maxItems {
		oldest := cm.order[0]
		cm.order = cm.order[1:]
		delete(cm.responses, oldest)
	}

	cm.responses[path] = CachedResponse{
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Body:       body,
		Timestamp:  time.Now(),
	}
	cm.order = append(cm.order, path)
}

type HostManager struct {
	allHosts     []string
	workingHosts []string
	mu           sync.RWMutex
	client       *http.Client
	userAgent    string
	cache        *CacheManager
}

func NewHostManager(timeout time.Duration, userAgent string) *HostManager {
	return &HostManager{
		client: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				ForceAttemptHTTP2: true,
				DisableKeepAlives: false,
				DialContext: (&net.Dialer{
					Timeout:   timeout,
					KeepAlive: 30 * time.Second,
				}).DialContext,
			},
		},
		userAgent: userAgent,
	}
}

func (hm *HostManager) UpdateAllHosts() {
	_, srvs, err := net.LookupSRV("api", "tcp", "radio-browser.info")
	if err != nil {
		log.Printf("[SRV] Lookup failed: %v", err)
		return
	}

	var hosts []string
	for _, srv := range srvs {
		hosts = append(hosts, fmt.Sprintf("https://%s", strings.TrimSuffix(srv.Target, ".")))
	}

	hm.mu.Lock()
	hm.allHosts = hosts
	hm.mu.Unlock()

	log.Printf("[SRV] Found hosts: %v", hosts)
}

func (hm *HostManager) isHostAlive(host string) bool {
	req, err := http.NewRequest("GET", host+"/json/stats", nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", hm.userAgent)

	resp, err := hm.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	var result struct{ Status string }
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return false
	}
	return result.Status == "OK"
}

func (hm *HostManager) UpdateWorkingHosts() {
	hm.mu.RLock()
	hosts := append([]string{}, hm.allHosts...)
	hm.mu.RUnlock()

	var wg sync.WaitGroup
	var alive []string
	var aliveMu sync.Mutex

	for _, h := range hosts {
		wg.Add(1)
		go func(host string) {
			defer wg.Done()
			if hm.isHostAlive(host) {
				aliveMu.Lock()
				alive = append(alive, host)
				aliveMu.Unlock()
			}
		}(h)
	}
	wg.Wait()

	hm.mu.Lock()
	hm.workingHosts = alive
	hm.mu.Unlock()

	log.Printf("[HEALTH] Working hosts: %v", alive)
}

func (hm *HostManager) GetRandomHost() string {
	hm.mu.RLock()
	defer hm.mu.RUnlock()

	if len(hm.workingHosts) == 0 {
		return ""
	}
	return hm.workingHosts[rand.Intn(len(hm.workingHosts))]
}

func (hm *HostManager) ProxyHandler(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	// Record hit
	hm.cache.RecordHit(path)

	// Serve from cache if available
	if cached, ok := hm.cache.Get(path); ok {
		log.Printf("[CACHE] Serving cached %s", path)
		for k, vv := range cached.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(cached.StatusCode)
		w.Write(cached.Body)
		return
	}

	target := hm.GetRandomHost()
	if target == "" {
		http.Error(w, "No available backends", http.StatusServiceUnavailable)
		log.Printf("[PROXY] No working hosts available for %s %s", r.Method, r.URL.Path)
		return
	}

	targetURL, err := url.Parse(target)
	if err != nil {
		http.Error(w, "Invalid target", http.StatusInternalServerError)
		return
	}

	start := time.Now()
	log.Printf("[PROXY] Forwarding %s %s → %s", r.Method, r.URL.Path, target)

	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	proxy.Transport = hm.client.Transport

	originalDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		originalDirector(req)
		req.Header.Set("User-Agent", hm.userAgent)
	}

	proxy.ModifyResponse = func(resp *http.Response) error {
		if hm.cache.ShouldCache(path) {
			hm.cache.Set(path, resp)
		}
		log.Printf("[PROXY] %s → %d in %s", target, resp.StatusCode, time.Since(start))
		return nil
	}

	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, err error) {
		log.Printf("[ERROR] Proxy error after %s: %v", time.Since(start), err)
		http.Error(rw, "Proxy error", http.StatusBadGateway)
	}

	proxy.ServeHTTP(w, r)
}

func main() {
	cfg := config.LoadConfig()
	manager := NewHostManager(cfg.RequestTimeout, cfg.UserAgent)
	manager.cache = NewCacheManager(1*time.Hour, 5)

	manager.UpdateAllHosts()
	manager.UpdateWorkingHosts()

	go func() {
		for range time.Tick(cfg.AllHostsRefresh) {
			manager.UpdateAllHosts()
		}
	}()
	go func() {
		for range time.Tick(cfg.WorkingCheckEvery) {
			manager.UpdateWorkingHosts()
		}
	}()

	http.HandleFunc("/", manager.ProxyHandler)
	log.Printf("[INIT] Proxy server listening on port %s", cfg.Port)
	log.Fatal(http.ListenAndServe(":"+cfg.Port, nil))
}
