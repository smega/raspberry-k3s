package main

// Buttons under the diagnostics message ( phone-actions, its own namespace
// and ServiceAccount: this service stays read-only ). For each alert, what
// a tap could sensibly do: restart its Deployment, cordon or uncordon its
// node, silence it for an hour. phone-actions mints a signed, one-time
// token per button and refuses anything outside its list; ntfy shows at
// most three.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
)

type button struct {
	Action string `json:"a"`
	Target string `json:"t"`
	label  string
}

// buttonsFor: the sensible taps for one alert, most useful first.
func buttonsFor(a alert) []button {
	t := targetOf(a.Labels)
	var out []button
	name := a.Labels["alertname"]
	switch {
	case a.Labels["deployment"] != "" && t.namespace != "":
		out = append(out, button{"restart", t.namespace + "/" + a.Labels["deployment"], "Restart " + a.Labels["deployment"]})
	case t.workload == "" && t.pod != "" && t.namespace != "":
		// A Deployment's pod: <deployment>-<replicaset hash>-<pod hash>.
		if parts := strings.Split(t.pod, "-"); len(parts) >= 3 {
			d := strings.Join(parts[:len(parts)-2], "-")
			out = append(out, button{"restart", t.namespace + "/" + d, "Restart " + d})
		}
	}
	if t.node != "" {
		if name == "NodeAutoCordoned" || name == "NodeCordonedTooLong" {
			out = append(out, button{"uncordon", t.node, "Uncordon " + t.node})
		} else {
			out = append(out, button{"cordon", t.node, "Cordon " + t.node})
		}
	}
	target := name
	if t.namespace != "" {
		target += "/" + t.namespace
	}
	out = append(out, button{"silence", target, "Silence 1 h"})
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// actions mints the buttons and returns them in ntfy's Actions syntax. A
// button phone-actions refuses ( a namespace it doesn't touch ) is left out.
func (s *server) actions(ctx context.Context, a alert) []string {
	if s.phone == "" {
		return nil
	}
	var out []string
	for _, b := range buttonsFor(a) {
		body, _ := json.Marshal(b)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.phone+"/internal/mint", bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := s.web.Do(req)
		if err != nil {
			log.Printf("phone-actions: %v", err)
			return out
		}
		var minted struct {
			URL string `json:"url"`
		}
		ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&minted) == nil && minted.URL != ""
		resp.Body.Close()
		if ok {
			out = append(out, fmt.Sprintf("http, %s, %s, method=POST, clear=true", b.label, minted.URL))
		}
	}
	return out
}

// confirm: phone-actions reports what a tap did; it goes to the phone as
// one more quiet message. Only reachable from inside ( NetworkPolicy ).
func (s *server) confirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var m struct{ Title, Text string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&m); err != nil || m.Text == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := s.ntfy.send(r.Context(), oneLine(m.Title, 80), m.Text, ""); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
