package middleware

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// CORSConfig configures Cross-Origin Resource Sharing (CORS) headers and preflight responses.
type CORSConfig struct {
	// AllowedOrigins lists permitted Origin header values, or "*" to allow any
	// origin (cannot be combined with AllowCredentials: true).
	AllowedOrigins []string

	// AllowOriginFunc dynamically evaluates whether origin is permitted when
	// AllowedOrigins does not match.
	AllowOriginFunc func(origin string) bool

	// AllowedMethods lists HTTP methods allowed on preflight requests.
	// Defaults to GET, HEAD, POST, PUT, PATCH, DELETE.
	AllowedMethods []string

	// AllowedHeaders lists request headers permitted on preflight requests.
	// Defaults to Accept, Authorization, Content-Type, X-Request-Id.
	AllowedHeaders []string

	// ExposedHeaders lists response headers exposed to browser scripts.
	ExposedHeaders []string

	// AllowCredentials sets Access-Control-Allow-Credentials: true.
	// Panics at startup if combined with wildcard "*" in AllowedOrigins.
	AllowCredentials bool

	// MaxAge sets Access-Control-Max-Age on preflight responses.
	// Defaults to 12 hours (set < 0 to omit the header).
	MaxAge time.Duration
}

// CORS handles Cross-Origin Resource Sharing headers and OPTIONS preflight requests.
func CORS(cfg CORSConfig) func(http.Handler) http.Handler {
	allowAll := false
	originSet := make(map[string]struct{}, len(cfg.AllowedOrigins))
	for _, raw := range cfg.AllowedOrigins {
		o := strings.TrimSpace(raw)
		if o == "" {
			continue
		}
		if o == "*" {
			allowAll = true
			continue
		}
		originSet[o] = struct{}{}
	}

	if allowAll && cfg.AllowCredentials {
		panic(`middleware.CORS: AllowCredentials cannot be combined with wildcard "*" AllowedOrigins`)
	}

	methods := cfg.AllowedMethods
	if len(methods) == 0 {
		methods = []string{
			http.MethodGet,
			http.MethodHead,
			http.MethodPost,
			http.MethodPut,
			http.MethodPatch,
			http.MethodDelete,
		}
	}
	methodsValue := strings.Join(methods, ", ")

	headers := cfg.AllowedHeaders
	if len(headers) == 0 {
		headers = []string{"Accept", "Authorization", "Content-Type", DefaultRequestIDHeader}
	}
	headersValue := strings.Join(headers, ", ")
	exposedValue := strings.Join(cfg.ExposedHeaders, ", ")

	var maxAgeValue string
	if cfg.MaxAge == 0 {
		maxAgeValue = strconv.Itoa(int((12 * time.Hour).Seconds()))
	} else if cfg.MaxAge > 0 {
		maxAgeValue = strconv.Itoa(int(cfg.MaxAge.Seconds()))
	}

	useWildcardHeader := allowAll && !cfg.AllowCredentials && cfg.AllowOriginFunc == nil

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			hdr := w.Header()
			if !useWildcardHeader {
				hdr.Add("Vary", "Origin")
			}

			origin := req.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, req)
				return
			}

			isPreflight := req.Method == http.MethodOptions && req.Header.Get("Access-Control-Request-Method") != ""
			if isPreflight {
				hdr.Add("Vary", "Access-Control-Request-Method")
				hdr.Add("Vary", "Access-Control-Request-Headers")
			}

			allowed := allowAll
			if !allowed {
				_, allowed = originSet[origin]
			}
			if !allowed && cfg.AllowOriginFunc != nil {
				allowed = cfg.AllowOriginFunc(origin)
			}

			if !allowed {
				if isPreflight {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				next.ServeHTTP(w, req)
				return
			}

			if useWildcardHeader {
				hdr.Set("Access-Control-Allow-Origin", "*")
			} else {
				hdr.Set("Access-Control-Allow-Origin", origin)
			}
			if cfg.AllowCredentials {
				hdr.Set("Access-Control-Allow-Credentials", "true")
			}

			if isPreflight {
				hdr.Set("Access-Control-Allow-Methods", methodsValue)
				hdr.Set("Access-Control-Allow-Headers", headersValue)
				if maxAgeValue != "" {
					hdr.Set("Access-Control-Max-Age", maxAgeValue)
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}

			if exposedValue != "" {
				hdr.Set("Access-Control-Expose-Headers", exposedValue)
			}
			next.ServeHTTP(w, req)
		})
	}
}
