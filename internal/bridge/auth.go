package bridge

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderBridgeNonce     = "X-Bridge-Nonce"
	HeaderBridgeTimestamp = "X-Bridge-Timestamp"
	HeaderBridgeSig       = "X-Bridge-Sig"
	HMACMaxSkew           = 60 * time.Second
	NonceTTL              = 2 * time.Minute
)

// ComputeRequestSig returns the lowercase hex HMAC-SHA256 signature for a
// client request bound to method, path+query, unix timestamp, and nonce.
func ComputeRequestSig(token, method, pathAndQuery, timestamp, nonce string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("req\n"))
	mac.Write([]byte(strings.ToUpper(method)))
	mac.Write([]byte("\n"))
	mac.Write([]byte(pathAndQuery))
	mac.Write([]byte("\n"))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("\n"))
	mac.Write([]byte(nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

// ComputeResponseSig returns the lowercase hex HMAC-SHA256 signature for a
// server response bound to the client's request nonce and raw response body.
func ComputeResponseSig(token, nonce string, rawBody []byte) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("resp\n"))
	mac.Write([]byte(nonce))
	mac.Write([]byte("\n"))
	mac.Write(rawBody)
	return hex.EncodeToString(mac.Sum(nil))
}

// verifyHMACRequest checks X-Bridge-Nonce, X-Bridge-Timestamp, and X-Bridge-Sig
// with bounded clock skew and single-use nonce replay protection.
func (s *Server) verifyHMACRequest(r *http.Request) bool {
	nonce := r.Header.Get(HeaderBridgeNonce)
	tsStr := r.Header.Get(HeaderBridgeTimestamp)
	sig := strings.ToLower(strings.TrimSpace(r.Header.Get(HeaderBridgeSig)))
	if len(nonce) < 16 || len(nonce) > 128 || tsStr == "" || len(sig) != 64 {
		return false
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return false
	}
	now := time.Now()
	diff := now.Sub(time.Unix(ts, 0))
	if diff < -HMACMaxSkew || diff > HMACMaxSkew {
		return false
	}
	expected := ComputeRequestSig(s.cfg.Token, r.Method, r.URL.RequestURI(), tsStr, nonce)
	if subtle.ConstantTimeCompare([]byte(sig), []byte(expected)) != 1 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seenNonces == nil {
		s.seenNonces = map[string]time.Time{}
	}
	cutoff := now.Add(-NonceTTL)
	for k, seenAt := range s.seenNonces {
		if seenAt.Before(cutoff) {
			delete(s.seenNonces, k)
		}
	}
	if _, replayed := s.seenNonces[nonce]; replayed {
		return false
	}
	s.seenNonces[nonce] = now
	return true
}

// signResponseIfHMAC attaches X-Bridge-Sig when the authenticated request used
// HMAC mutual authentication (carrying X-Bridge-Nonce).
func (s *Server) signResponseIfHMAC(w http.ResponseWriter, r *http.Request, rawBody []byte) {
	nonce := r.Header.Get(HeaderBridgeNonce)
	if nonce == "" {
		return
	}
	w.Header().Set(HeaderBridgeSig, ComputeResponseSig(s.cfg.Token, nonce, rawBody))
}

func (s *Server) writeAuthedJSON(w http.ResponseWriter, r *http.Request, code int, payload any) {
	body := marshalJSON(payload)
	s.signResponseIfHMAC(w, r, body)
	w.Header().Set("content-type", "application/json")
	w.Header().Set("content-length", strconv.Itoa(len(body)))
	w.WriteHeader(code)
	_, _ = w.Write(body)
}
