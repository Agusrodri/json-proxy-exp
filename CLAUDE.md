# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
# Run
TARGET_RPC_URL=https://eth.llamarpc.com go run main.go

# Build
go build -o json-proxy-exp .

# Test (manual E2E — no automated test suite)
curl -s -X POST http://localhost:8080/ \
  -H "Authorization: Bearer test-key-123" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","method":"eth_chainId","params":[],"id":1}'
```

## Architecture

Single-file Go HTTP server (`main.go`) that sits in front of a JSON-RPC upstream. The request pipeline is:

```
POST only → rate limiter (10 req/s, burst 20) → auth check → method allowlist → reverse proxy → TARGET_RPC_URL
```

Middleware is composed as plain `http.Handler` wrappers: `rateLimiter` wraps `rpcGateway` wraps `newRPCProxy`. The proxy uses `httputil.NewSingleHostReverseProxy` with a custom director that fixes the scheme/host/path to always point at `TARGET_RPC_URL`, ignoring the incoming request path.

**Configuration:**
- `TARGET_RPC_URL` env var — required upstream endpoint
- API key is hardcoded as `test-key-123` (Bearer token)
- Allowed methods: `eth_chainId`, `eth_blockNumber`, `eth_call`

All structured logs are emitted as JSON via `log/slog` to stdout.
