package server

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"ask-board/internal/settings"
)

// OtherMac is the board of a Mac that the owner sits at.
type OtherMac struct {
	mac    settings.Mac
	client *http.Client
}

func NewOtherMac(m settings.Mac) *OtherMac {
	return &OtherMac{mac: m, client: &http.Client{
		// launchd ends a stopping server after 5 seconds, and the phone alert still has to go out in that time.
		Timeout:       2 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (o *OtherMac) send(a macAlert) (here bool, err error) {
	body, _ := json.Marshal(a)
	req, err := http.NewRequest("POST", o.mac.Address+"/api/alert", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+o.mac.Key)
	resp, err := o.client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("it answered %s", resp.Status)
	}
	var answer struct {
		Here bool `json:"here"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&answer); err != nil {
		return false, fmt.Errorf("reading its answer: %w", err)
	}
	return answer.Here, nil
}

// atOtherMac counts a failed send as away, so the iPhone still alerts.
func (s *Server) atOtherMac(a macAlert) bool {
	if s.cfg.OtherMac == nil {
		return false
	}
	here, err := s.cfg.OtherMac.send(a)
	if err != nil {
		log.Printf("alert to the other Mac: %v", err)
	}
	return here
}

func (s *Server) alertAllowed(w http.ResponseWriter, r *http.Request) bool {
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case r.Header["Origin"] != nil:
		writeError(w, http.StatusForbidden, "the alert route refuses requests from a browser")
	case !ok || s.cfg.AlertKey == "" || subtle.ConstantTimeCompare([]byte(bearer), []byte(s.cfg.AlertKey)) != 1:
		writeError(w, http.StatusUnauthorized, "the alert key is missing or wrong")
	default:
		return true
	}
	return false
}

func (s *Server) alert(w http.ResponseWriter, r *http.Request) {
	var a macAlert
	if err := decode(r, &a); err != nil {
		writeFailure(w, err)
		return
	}
	if path, ok := strings.CutPrefix(a.Link, appThreads); a.Link != "" && !(ok && isThread(path)) {
		writeError(w, http.StatusBadRequest, "the link is not a T3 thread")
		return
	}
	taken := s.macs.send(a)
	writeJSON(w, http.StatusOK, map[string]bool{"here": taken && !s.macIdle()})
}
