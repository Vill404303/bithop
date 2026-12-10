package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

const (
	sessionCookieName = "bithop_sid"
	sessionMaxAgeSecs = 30 * 24 * 3600
)

func (s *Server) ensureSession(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(sessionCookieName); err == nil && isValidSessionID(c.Value) {
		return c.Value
	}

	sid := generateSessionID()
	isHTTPS := r.TLS != nil || (s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sid,
		Path:     "/",
		MaxAge:   sessionMaxAgeSecs,
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
	return sid
}

// workspaceTag derives a short non-sensitive label from the session ID for display
// without exposing the raw HttpOnly cookie value to client JavaScript.
func workspaceTag(sid string) string {
	sum := sha256.Sum256([]byte("bithop-ws:" + sid))
	return "WS-" + strings.ToUpper(hex.EncodeToString(sum[:3]))
}

func workspaceSeedSuffix(sid string) string {
	sum := sha256.Sum256([]byte("bithop-seed:" + sid))
	return hex.EncodeToString(sum[:2])
}

func generateSessionID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(raw[:])
}

func isValidSessionID(v string) bool {
	if len(v) != 32 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
