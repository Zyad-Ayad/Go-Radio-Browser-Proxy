# Radio Browser Reverse Proxy

This is a reverse proxy server written in Go for use with [Radio Browser](https://www.radio-browser.info). It dynamically discovers available backend hosts using DNS SRV records and balances requests across only the responsive instances.

## Overview

The proxy performs the following:

- Resolves Radio Browser API hosts via SRV lookup (`_api._tcp.radio-browser.info`)
- Periodically updates the full list of discovered hosts
- Checks which hosts are reachable and responsive (`/json/stats` health check)
- Forwards incoming HTTP requests to a randomly selected working host
- Sets a custom User-Agent and handles errors gracefully
- Cache "hot" endpoints.

## Usage

1. Clone the repository and ensure Go is installed.
2. Review and configure parameters in `config/config.go` (or via environment variables if applicable).
3. Start the proxy:

    ```bash
    go run app.go
    ```

4. The server listens on the configured port and forwards all HTTP traffic to available Radio Browser API backends.

## Project Structure

```
.
├── app.go          # Main proxy server implementation
├── config/         # Configuration loading
├── go.mod
├── go.sum
```
