package main

// `phone-actions rotate-key`, monthly from a CronJob ( deploy/rotate-key.yaml ):
// a new signing key, so a key that leaked is only good until the next
// one. Nobody needs its value, so nothing outside the cluster holds it:
// not git, not the laptop. In order:
//
//  1. the Secret phone-actions-key gets the new key
//  2. the Deployment restarts ( it reads the key at start ); buttons sent
//     in the last 30 minutes stop working, so it runs at night
//  3. the ConfigMap phone-actions-key-rotation gets the time, which
//     alert-diagnostics exports as credential_changed_timestamp_seconds:
//     a rotation that stops happening pages ( CredentialRotationDue )

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"strconv"
	"time"
)

const (
	keySecretPath  = "/api/v1/namespaces/phone-actions/secrets/phone-actions-key"
	deploymentPath = "/apis/apps/v1/namespaces/phone-actions/deployments/phone-actions"
	rotationCMPath = "/api/v1/namespaces/phone-actions/configmaps/phone-actions-key-rotation"
	rotatedAtAnnot = "smega.eu/key-rotated-at"
)

// newKey: 32 random bytes as hex, the same 64 characters main reads.
func newKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func rotateKey(ctx context.Context, k *kubeClient, now time.Time) error {
	key, err := newKey()
	if err != nil {
		return fmt.Errorf("new key: %w", err)
	}
	at := now.UTC().Format(time.RFC3339)
	if err := k.patch(ctx, keySecretPath, map[string]any{
		"metadata": map[string]any{"annotations": map[string]string{rotatedAtAnnot: at}},
		"data":     map[string]string{"key": base64.StdEncoding.EncodeToString([]byte(key))},
	}); err != nil {
		return fmt.Errorf("secret: %w", err)
	}
	if err := k.patch(ctx, deploymentPath, map[string]any{
		"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{
			"annotations": map[string]string{rotatedAtAnnot: at},
		}}},
	}); err != nil {
		return fmt.Errorf("restart: %w ( the new key is in the Secret; restart by hand )", err)
	}
	if err := k.patch(ctx, rotationCMPath, map[string]any{
		"data": map[string]string{"rotatedAt": strconv.FormatInt(now.Unix(), 10)},
	}); err != nil {
		return fmt.Errorf("record: %w", err)
	}
	k.event(ctx, "phone-actions", "Deployment", "apps/v1", "phone-actions", "signing key rotated; buttons sent before now no longer work")
	log.Printf("signing key rotated at %s", at)
	return nil
}
