package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// The only things a button can do. Everything else is refused before a
// token is even minted, and again when one is used.
var (
	// Namespaces whose Deployments a button may restart: the public apps
	// and the stack that watches them. Not kube-system, kong or flux-system.
	restartNamespaces = map[string]bool{"public-demo": true, "public-dashboard": true, "monitoring": true, "observability": true}
	dnsName           = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
	alertName         = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,99}$`)
)

const silenceFor = time.Hour

func describe(c claim) string {
	switch c.Action {
	case "restart":
		return "restart " + c.Target
	case "cordon", "uncordon":
		return c.Action + " " + c.Target
	case "silence":
		return "silence " + c.Target + " for an hour"
	}
	return c.Action + " " + c.Target
}

// check: is this action on this target allowed at all? Shape only; the
// target's existence and the control-plane rule are checked on use.
func check(c claim) error {
	switch c.Action {
	case "restart":
		ns, name, ok := strings.Cut(c.Target, "/")
		if !ok || !restartNamespaces[ns] || !dnsName.MatchString(name) {
			return fmt.Errorf("restart: %q is not a Deployment in an allowed namespace", c.Target)
		}
	case "cordon", "uncordon":
		if !dnsName.MatchString(c.Target) {
			return fmt.Errorf("%s: %q is not a node name", c.Action, c.Target)
		}
	case "silence":
		name, ns, _ := strings.Cut(c.Target, "/")
		if !alertName.MatchString(name) || (ns != "" && !dnsName.MatchString(ns)) {
			return fmt.Errorf("silence: %q is not alertname[/namespace]", c.Target)
		}
	default:
		return fmt.Errorf("unknown action %q", c.Action)
	}
	return nil
}

func (s *server) run(ctx context.Context, c claim, now time.Time) (string, error) {
	if err := check(c); err != nil {
		return "", err
	}
	stamp := now.UTC().Format(time.RFC3339)
	switch c.Action {
	case "restart":
		ns, name, _ := strings.Cut(c.Target, "/")
		patch := map[string]any{"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{
			"annotations": map[string]string{"kubectl.kubernetes.io/restartedAt": stamp, "smega.eu/restarted-by": "phone-actions"},
		}}}}
		if err := s.kube.patch(ctx, fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments/%s", ns, name), patch); err != nil {
			return "", err
		}
		s.kube.event(ctx, ns, "Deployment", "apps/v1", name, "Restarted from the phone ( ntfy button )")
		return "Restarted " + c.Target, nil
	case "cordon", "uncordon":
		var n struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		}
		if err := s.kube.get(ctx, "/api/v1/nodes/"+c.Target, &n); err != nil {
			return "", err
		}
		if _, cp := n.Metadata.Labels["node-role.kubernetes.io/control-plane"]; cp {
			return "", errors.New("the control plane is never cordoned from the phone")
		}
		by := map[string]any{"smega.eu/cordoned-by": "phone-actions", "smega.eu/cordoned-at": stamp}
		if c.Action == "uncordon" {
			by = map[string]any{"smega.eu/cordoned-by": nil, "smega.eu/cordoned-at": nil}
		}
		patch := map[string]any{"spec": map[string]any{"unschedulable": c.Action == "cordon"}, "metadata": map[string]any{"annotations": by}}
		if err := s.kube.patch(ctx, "/api/v1/nodes/"+c.Target, patch); err != nil {
			return "", err
		}
		s.kube.event(ctx, "default", "Node", "v1", c.Target, strings.ToUpper(c.Action[:1])+c.Action[1:]+"ed from the phone ( ntfy button )")
		return strings.ToUpper(c.Action[:1]) + c.Action[1:] + "ed " + c.Target + "; pods are not moved", nil
	case "silence":
		name, ns, _ := strings.Cut(c.Target, "/")
		matchers := []map[string]any{{"name": "alertname", "value": name, "isRegex": false, "isEqual": true}}
		if ns != "" {
			matchers = append(matchers, map[string]any{"name": "namespace", "value": ns, "isRegex": false, "isEqual": true})
		}
		body, _ := json.Marshal(map[string]any{
			"matchers": matchers, "startsAt": stamp, "endsAt": now.Add(silenceFor).UTC().Format(time.RFC3339),
			"createdBy": "phone-actions", "comment": "from the phone ( ntfy button ), token " + c.Nonce,
		})
		if err := s.post(ctx, s.alertmanager+"/api/v2/silences", body); err != nil {
			return "", err
		}
		return "Silenced " + c.Target + " for an hour", nil
	}
	return "", fmt.Errorf("unknown action %q", c.Action)
}
