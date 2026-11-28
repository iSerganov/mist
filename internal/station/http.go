package station

import (
	"crypto/subtle"
	"io"
	"net/http"
	"strings"

	"github.com/iSerganov/mist"
)

const (
	// Mount is the path listeners tune in at.
	Mount = "/stream.ogg"
	// maxMessage caps an admin request body; a frame holds far less anyway.
	maxMessage = 64 << 10
)

// Handler serves the stream at Mount and PUT /admin/message, which needs
// "Authorization: Bearer <token>".
func (s *Station) Handler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Mount, s.listen)
	mux.HandleFunc("PUT /admin/message", s.putMessage(token))
	return mux
}

// listen streams the Ring to one listener until either side stops.
func (s *Station) listen(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "audio/ogg")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	flush := http.NewResponseController(w).Flush
	cur := s.ring.Subscribe()
	for {
		pg, err := cur.Next(r.Context())
		if err != nil {
			return
		}
		if _, err := w.Write(pg); err != nil || flush() != nil {
			return
		}
	}
}

func (s *Station) putMessage(token string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessage))
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		if len(body) == 0 {
			http.Error(w, "empty message", http.StatusBadRequest)
			return
		}
		s.SetMessage(mist.Text(string(body)))
		w.WriteHeader(http.StatusNoContent)
	}
}

func authorized(r *http.Request, token string) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}
