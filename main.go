package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"

	"golang.org/x/time/rate"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	ID      json.RawMessage `json:"id"`
}

type jsonRPCError struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcError        `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

const apiKey = "test-key-123"

var allowedMethods = map[string]bool{
	"eth_chainId":     true,
	"eth_blockNumber": true,
	"eth_call":        true,
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	rawTarget := os.Getenv("TARGET_RPC_URL")
	if rawTarget == "" {
		log.Fatal("TARGET_RPC_URL environment variable is required")
	}

	target, err := url.Parse(rawTarget)
	if err != nil {
		log.Fatalf("invalid TARGET_RPC_URL: %v", err)
	}

	addr := ":8080"
	slog.Info("server starting", "addr", addr, "target", target.String())

	limiter := rate.NewLimiter(10, 20)

	proxy := newRPCProxy(target)
	http.Handle("/", rateLimiter(limiter, rpcGateway(proxy)))
	log.Fatal(http.ListenAndServe(addr, nil))
}

func writeRPCError(w http.ResponseWriter, statusCode int, rpcCode int, msg string, id json.RawMessage) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(jsonRPCError{
		JSONRPC: "2.0",
		ID:      id,
		Error:   rpcError{Code: rpcCode, Message: msg},
	})
}

func rateLimiter(lim *rate.Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !lim.Allow() {
			slog.Warn("rate_limit_exceeded", "client_ip", clientIP(r))
			http.Error(w, `{"error":"too many requests"}`, http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if i := strings.IndexByte(fwd, ','); i != -1 {
			return strings.TrimSpace(fwd[:i])
		}
		return fwd
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func rpcGateway(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)

		if r.Method != http.MethodPost {
			slog.Warn("method_not_allowed",
				"client_ip", ip,
				"http_method", r.Method,
			)
			http.Error(w, "only POST is allowed", http.StatusMethodNotAllowed)
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			slog.Error("body read failed", "client_ip", ip)
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		r.Body.Close()

		var rpcReq jsonRPCRequest
		if err := json.Unmarshal(body, &rpcReq); err != nil {
			slog.Warn("invalid payload", "client_ip", ip)
			http.Error(w, "invalid JSON-RPC payload", http.StatusBadRequest)
			return
		}

		authOK := r.Header.Get("Authorization") == "Bearer "+apiKey
		methodAllowed := allowedMethods[rpcReq.Method]

		authStatus := "success"
		if !authOK {
			authStatus = "failed"
		}
		policy := "allow"
		if !authOK || !methodAllowed {
			policy = "deny"
		}

		slog.Info("rpc_request",
			"client_ip", ip,
			"method", rpcReq.Method,
			"auth", authStatus,
			"policy", policy,
		)

		if !authOK {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}

		if !methodAllowed {
			writeRPCError(w, http.StatusForbidden, -32601, "method not allowed: "+rpcReq.Method, rpcReq.ID)
			return
		}

		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		next.ServeHTTP(w, r)
	})
}

func newRPCProxy(target *url.URL) http.Handler {
	proxy := httputil.NewSingleHostReverseProxy(target)

	originalDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		originalDirector(req)
		req.URL.Scheme = target.Scheme
		req.URL.Host = target.Host
		req.URL.Path = target.Path
		req.Host = target.Host
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	})
}
