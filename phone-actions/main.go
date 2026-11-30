// phone-actions: the buttons under an alert on my phone. alert-diagnostics
// asks for a signed token per button ( /internal/mint, port 8081, reachable
// from it alone ); ntfy shows them; a tap POSTs the token to
// https://api-status.smega.eu/act/<token> ( port 8080, through Kong ),
// which does that one thing: restart a Deployment, cordon or uncordon a
// worker, silence an alert for an hour.
//
// A token is signed ( HMAC, the key in Secret phone-actions-key ), names
// one action and one target, expires after 30 minutes and works once.
// What it may name is a short list ( actions.go ), checked when it is
// minted and again when it is used. The ServiceAccount can do no more than
// that list. Standard library only.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

var errUsed = errors.New("this button was already used")

type server struct {
	key          []byte
	kube         *kubeClient
	web          *http.Client
	alertmanager string
	confirm      string // alert-diagnostics' /confirm
	publicBase   string
}

func (s *server) post(ctx context.Context, url string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.web.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return nil
}

// mint: alert-diagnostics asks for a button. Internal port only.
func (s *server) mint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var c claim
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&c); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := check(c); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	c.Nonce = newNonce()
	c.Exp = time.Now().Add(tokenTTL).Unix()
	json.NewEncoder(w).Encode(map[string]string{"url": s.publicBase + "/act/" + sign(s.key, c), "does": describe(c)})
}

// act: a tap. GET only says what the button would do ( a link preview
// must never act ); POST does it.
func (s *server) act(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.URL.Path, "/act/")
	now := time.Now()
	c, err := verify(s.key, tok, now)
	if err != nil {
		http.Error(w, "this button doesn't work: "+err.Error(), http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		fmt.Fprintf(w, "This button would %s ( until %s UTC ). Use it from the notification.\n", describe(c), time.Unix(c.Exp, 0).UTC().Format("15:04"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.kube.markUsed(ctx, c, now); err != nil {
		// Not 502/503/504: the VPS's nginx swaps those for the status
		// page's stand-in ( puppet-production status.conf ), and the
		// reason would be lost.
		code := http.StatusConflict
		if !errors.Is(err, errUsed) {
			code = http.StatusInternalServerError
			log.Printf("%s: can't record the token ( %v ), refusing", describe(c), err)
			err = errors.New("can't record the button's use, nothing done")
		}
		http.Error(w, err.Error(), code)
		return
	}
	done, err := s.run(ctx, c, now)
	if err != nil {
		log.Printf("%s: %v", describe(c), err)
		s.tell(ctx, "Phone action failed", describe(c)+": "+err.Error())
		http.Error(w, "failed: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	log.Printf("%s: done", describe(c))
	s.tell(ctx, "Done from the phone", done)
	fmt.Fprintln(w, done)
}

// tell sends the result to the phone, through alert-diagnostics ( it has
// the ntfy topic ). Best effort: the tap's own answer says it too.
func (s *server) tell(ctx context.Context, title, text string) {
	body, _ := json.Marshal(map[string]string{"title": title, "text": text})
	if err := s.post(ctx, s.confirm, body); err != nil {
		log.Printf("confirm: %v", err)
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "rotate-key" {
		kube, err := inCluster()
		if err != nil {
			log.Fatalf("kubernetes: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := rotateKey(ctx, kube, time.Now()); err != nil {
			log.Fatalf("rotate-key: %v", err)
		}
		return
	}
	key, err := os.ReadFile("/etc/phone-actions/key")
	if err != nil || len(bytes.TrimSpace(key)) < 32 {
		log.Fatalf("signing key: missing or shorter than 32 bytes")
	}
	kube, err := inCluster()
	if err != nil {
		log.Fatalf("kubernetes: %v", err)
	}
	s := &server{
		key:          bytes.TrimSpace(key),
		kube:         kube,
		web:          &http.Client{Timeout: 10 * time.Second},
		alertmanager: strings.TrimRight(os.Getenv("ALERTMANAGER_URL"), "/"),
		confirm:      os.Getenv("CONFIRM_URL"),
		publicBase:   strings.TrimRight(os.Getenv("PUBLIC_BASE"), "/"),
	}
	health := func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") }

	public := http.NewServeMux()
	public.HandleFunc("/act/", s.act)
	public.HandleFunc("/healthz", health)
	internal := http.NewServeMux()
	internal.HandleFunc("/internal/mint", s.mint)
	internal.HandleFunc("/healthz", health)

	go func() {
		srv := &http.Server{Addr: ":8081", Handler: internal, ReadHeaderTimeout: 5 * time.Second}
		log.Fatal(srv.ListenAndServe())
	}()
	log.Printf("phone-actions on :8080 ( public ) and :8081 ( internal )")
	srv := &http.Server{Addr: ":8080", Handler: public, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
