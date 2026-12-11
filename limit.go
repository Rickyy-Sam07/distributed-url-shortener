package main

import (
	"net/http"
	"net/netip"
	"strconv"

	"github.com/redis/go-redis/v9"
)

var incrementWindow = redis.NewScript(`
local requests = redis.call('INCR', KEYS[1])
if requests == 1 then
    redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return {requests, redis.call('PTTL', KEYS[1])}
`)

func (a shortener) limited(bucket string, quota int64, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		redisKey := "short:limit:" + bucket + ":" + clientIP(r)
		result, err := incrementWindow.Run(r.Context(), a.cache, []string{redisKey}, 60000).Slice()
		if err != nil || len(result) != 2 {
			replyError(w, http.StatusServiceUnavailable, "The shared rate limiter is unavailable.")
			return
		}
		used, ok := result[0].(int64)
		ms, ttlOK := result[1].(int64)
		if !ok || !ttlOK {
			replyError(w, http.StatusServiceUnavailable, "The shared rate limiter returned an invalid result.")
			return
		}
		w.Header().Set("X-RateLimit-Limit", strconv.FormatInt(quota, 10))
		w.Header().Set("X-RateLimit-Remaining", strconv.FormatInt(max(0, quota-used), 10))
		if used > quota {
			w.Header().Set("Retry-After", strconv.FormatInt(max(1, (ms+999)/1000), 10))
			replyError(w, http.StatusTooManyRequests, "Rate limit reached. Try again in a moment.")
			return
		}
		next(w, r)
	}
}

func clientIP(r *http.Request) string {
	// Only the gateway can reach the backend containers and it sets this header.
	if addr, err := netip.ParseAddr(r.Header.Get("X-Client-IP")); err == nil {
		return addr.Unmap().String()
	}
	if remote, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return remote.Addr().Unmap().String()
	}
	return "unknown"
}
