package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const saDir = "/var/run/secrets/kubernetes.io/serviceaccount"

type kubeClient struct {
	base  string
	token string
	http  *http.Client
}

func inCluster() (*kubeClient, error) {
	token, err := os.ReadFile(saDir + "/token")
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(saDir + "/ca.crt")
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("no CA certificate in %s/ca.crt", saDir)
	}
	return &kubeClient{
		base:  "https://kubernetes.default.svc",
		token: strings.TrimSpace(string(token)),
		http: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}},
	}, nil
}

func (k *kubeClient) do(ctx context.Context, method, path, ctype string, body any, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.base+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+k.token)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := k.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("%s %s: HTTP %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
	}
	return nil
}

func (k *kubeClient) get(ctx context.Context, path string, out any) error {
	return k.do(ctx, http.MethodGet, path, "", nil, out)
}

// patch is a JSON merge patch: null removes a key.
func (k *kubeClient) patch(ctx context.Context, path string, body any) error {
	return k.do(ctx, http.MethodPatch, path, "application/merge-patch+json", body, nil)
}

// event records what a button did, next to the object it did it to.
func (k *kubeClient) event(ctx context.Context, ns, kind, apiVersion, name, msg string) {
	now := time.Now().UTC().Format(time.RFC3339)
	ev := map[string]any{
		"metadata":       map[string]any{"generateName": "phone-actions-", "namespace": ns},
		"involvedObject": map[string]any{"kind": kind, "apiVersion": apiVersion, "name": name, "namespace": map[bool]string{true: "", false: ns}[kind == "Node"]},
		"reason":         "PhoneAction", "message": msg, "type": "Normal",
		"source":         map[string]any{"component": "phone-actions"},
		"firstTimestamp": now, "lastTimestamp": now, "count": 1,
	}
	if err := k.do(ctx, http.MethodPost, "/api/v1/namespaces/"+ns+"/events", "application/json", ev, nil); err != nil {
		log.Printf("event: %v", err)
	}
}

// The used nonces live in a ConfigMap, so a restart doesn't make a used
// token usable again: nonce -> expiry ( unix seconds ).
const usedPath = "/api/v1/namespaces/phone-actions/configmaps/phone-actions-used"

type configMap struct {
	Metadata struct {
		ResourceVersion string `json:"resourceVersion,omitempty"`
	} `json:"metadata"`
	Data map[string]string `json:"data"`
}

// markUsed records the nonce, or fails if it is already there. The
// resourceVersion makes it compare-and-swap: two taps at once can't both
// pass.
func (k *kubeClient) markUsed(ctx context.Context, c claim, now time.Time) error {
	var cm configMap
	if err := k.get(ctx, usedPath, &cm); err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	if _, ok := cm.Data[c.Nonce]; ok {
		return errUsed
	}
	for n, exp := range cm.Data {
		var e int64
		if _, err := fmt.Sscan(exp, &e); err != nil || e < now.Unix() {
			delete(cm.Data, n)
		}
	}
	cm.Data[c.Nonce] = fmt.Sprint(c.Exp)
	body := map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "phone-actions-used", "namespace": "phone-actions", "resourceVersion": cm.Metadata.ResourceVersion},
		"data":     cm.Data,
	}
	return k.do(ctx, http.MethodPut, usedPath, "application/json", body, nil)
}
