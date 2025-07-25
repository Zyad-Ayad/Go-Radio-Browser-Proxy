package main

import (
	"encoding/json"
	"fmt"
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

type HostManager struct {
	allHosts     []string
	workingHosts []string
	mu           sync.RWMutex
	client       *http.Client
	userAgent    string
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
	rand.Seed(time.Now().UnixNano())

	cfg := config.LoadConfig()
	manager := NewHostManager(cfg.RequestTimeout, cfg.UserAgent)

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
