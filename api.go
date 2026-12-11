package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/redis/go-redis/v9"
)

type shortener struct {
	store    linkStore
	cache    *redis.Client
	apiKey   string
	instance string
}

var validCode = regexp.MustCompile(`^[A-Za-z0-9_-]{8}$`)

func (a shortener) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", asset("text/html; charset=utf-8", dashboardHTML))
	mux.HandleFunc("GET /dashboard.css", asset("text/css; charset=utf-8", dashboardCSS))
	mux.HandleFunc("GET /dashboard.js", asset("text/javascript; charset=utf-8", dashboardJS))
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("GET /r/{code}", a.limited("redirect", 120, a.redirect))
	mux.HandleFunc("GET /api/overview", a.limited("overview", 120, a.authorize(a.overview)))
	mux.HandleFunc("POST /api/links", a.limited("create", 20, a.authorize(a.create)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Backend", a.instance)
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a shortener) authorize(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare([]byte(token), []byte(a.apiKey)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="shortener"`)
			replyError(w, http.StatusUnauthorized, "Enter a valid dashboard API key.")
			return
		}
		next(w, r)
	}
}

func (a shortener) health(w http.ResponseWriter, r *http.Request) {
	for _, db := range a.store {
		if err := db.PingContext(r.Context()); err != nil {
			replyError(w, http.StatusServiceUnavailable, "A database shard is unavailable.")
			return
		}
	}
	if err := a.cache.Ping(r.Context()).Err(); err != nil {
		replyError(w, http.StatusServiceUnavailable, "Redis is unavailable.")
		return
	}
	reply(w, http.StatusOK, map[string]string{"status": "ok", "backend": a.instance})
}

func (a shortener) create(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL string `json:"url"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		replyError(w, http.StatusBadRequest, "Send a JSON object containing a URL.")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		replyError(w, http.StatusBadRequest, "Send exactly one JSON object.")
		return
	}
	destination, err := validatedURL(input.URL)
	if err != nil {
		replyError(w, http.StatusBadRequest, err.Error())
		return
	}
	link, err := a.store.create(r.Context(), destination)
	if err != nil {
		slog.Error("Could not create short link", "error", err)
		replyError(w, http.StatusServiceUnavailable, "Could not save the short link.")
		return
	}
	w.Header().Set("Location", link.Path)
	reply(w, http.StatusCreated, link)
}

func validatedURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 2048 || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return "", errors.New("Enter a URL of at most 2,048 bytes with spaces encoded as %20.")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return "", errors.New("Enter an absolute HTTP or HTTPS URL without embedded credentials.")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("Only HTTP and HTTPS destinations are supported.")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("Enter a valid URL port.")
		}
	}
	return u.String(), nil
}

func (a shortener) redirect(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if !validCode.MatchString(code) {
		http.NotFound(w, r)
		return
	}
	cacheKey := "short:url:" + code
	destination, err := a.cache.Get(r.Context(), cacheKey).Result()
	if err == nil {
		w.Header().Set("X-Cache", "HIT")
		http.Redirect(w, r, destination, http.StatusFound)
		return
	}
	cacheMiss := errors.Is(err, redis.Nil)
	destination, err = a.store.resolve(r.Context(), code)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Error("Could not resolve short link", "error", err)
		replyError(w, http.StatusServiceUnavailable, "Could not resolve the short link.")
		return
	}
	if cacheMiss {
		w.Header().Set("X-Cache", "MISS")
		if err := a.cache.Set(r.Context(), cacheKey, destination, 5*time.Minute).Err(); err != nil {
			slog.Warn("Could not cache short link", "error", err)
		}
	} else {
		w.Header().Set("X-Cache", "BYPASS")
	}
	http.Redirect(w, r, destination, http.StatusFound)
}

func (a shortener) overview(w http.ResponseWriter, r *http.Request) {
	result, err := a.store.dashboard(r.Context())
	if err != nil {
		slog.Error("Could not read link dashboard", "error", err)
		replyError(w, http.StatusServiceUnavailable, "Could not load the dashboard from both shards.")
		return
	}
	result.Backend = a.instance
	reply(w, http.StatusOK, result)
}

func replyError(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}

func reply(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Warn("Could not write JSON response", "error", err, "status", status)
	}
}
