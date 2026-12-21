package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fabianrwx/cadence/internal/broker"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
)

func runGitCredential(args []string) error {
	fs := flag.NewFlagSet("git-credential", flag.ExitOnError)
	brokerURL := fs.String("url", "http://127.0.0.1:8080/internal/git-credential", "Cadence credential broker URL")
	host := fs.String("host", "", "Expected scheme://host")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// git invokes helpers with a trailing operation arg: get | store | erase.
	if fs.NArg() > 0 && fs.Arg(0) != "get" {
		return nil
	}
	return broker.RunGitCredentialHelper(context.Background(), *brokerURL, *host, "", os.Stdin, os.Stdout)
}

func runSelfTest(args []string) error {
	fs := flag.NewFlagSet("self-test", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	key, err := loadExistingKeyOnly(*dataDir)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, filepath.Join(*dataDir, "cadence.db"))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	projects, err := st.ListProjects(ctx)
	if err != nil {
		return err
	}
	checked := 0
	for _, p := range projects {
		if p.GitCredentialEncrypted != "" {
			checked++
			if _, err := secret.Decrypt(p.GitCredentialEncrypted, key); err != nil {
				return fmt.Errorf("self-test FAILED on project %s (%s) git credential: %w", p.Key, p.ID, err)
			}
		}
		if p.WebhookSecretEncrypted != "" {
			checked++
			if _, err := secret.Decrypt(p.WebhookSecretEncrypted, key); err != nil {
				return fmt.Errorf("self-test FAILED on project %s (%s) webhook secret: %w", p.Key, p.ID, err)
			}
		}
	}
	provCreds, err := st.ListProviderCredentials(ctx)
	if err != nil {
		return err
	}
	provChecked := 0
	for _, c := range provCreds {
		if c.CredentialEncrypted == "" {
			continue
		}
		provChecked++
		if _, err := secret.Decrypt(c.CredentialEncrypted, key); err != nil {
			return fmt.Errorf("self-test FAILED on provider key %s: %w", c.EnvVar, err)
		}
	}
	fmt.Printf("Credential self-test OK (key_id=%s, verified=%d project credential(s), %d provider key(s))\n", secret.KeyID(key), checked, provChecked)
	return nil
}

func runRotateKey(args []string) error {
	fs := flag.NewFlagSet("rotate-key", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Data directory")
	newKeyStr := fs.String("new-key", "", "Base64url 32-byte new key (generated if empty)")
	dryRun := fs.Bool("dry-run", false, "Preview rotation without modifying DB or key file")
	revokeAll := fs.Bool("revoke-all", false, "Break-glass: wipe all stored git credentials instead of re-encrypting")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()

	var oldKey []byte
	var err error
	if !*revokeAll {
		oldKey, err = loadExistingKeyOnly(*dataDir)
		if err != nil {
			return err
		}
	}

	var newKey []byte
	if strings.TrimSpace(*newKeyStr) != "" {
		newKey, err = secret.DecodeKey(*newKeyStr)
		if err != nil {
			return err
		}
	} else {
		newKey = make([]byte, 32)
		if _, err := rand.Read(newKey); err != nil {
			return err
		}
	}

	st, err := store.Open(ctx, filepath.Join(*dataDir, "cadence.db"))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	projects, err := st.ListProjects(ctx)
	if err != nil {
		return err
	}

	type planItem struct {
		id, key, nextGitCT, nextWebhookCT string
		updateGit, updateWebhook          bool
	}
	var plan []planItem
	for _, p := range projects {
		var item planItem
		item.id, item.key = p.ID, p.Key
		if p.GitCredentialEncrypted != "" {
			if *revokeAll {
				item.updateGit = true
				item.nextGitCT = ""
			} else {
				rot, changed, err := secret.Reencrypt(p.GitCredentialEncrypted, oldKey, newKey)
				if err != nil {
					return fmt.Errorf("rotate-key: project %s git: %w", p.Key, err)
				}
				if changed {
					item.updateGit = true
					item.nextGitCT = rot
				}
			}
		}
		if p.WebhookSecretEncrypted != "" {
			if *revokeAll {
				item.updateWebhook = true
				item.nextWebhookCT = ""
			} else {
				rot, changed, err := secret.Reencrypt(p.WebhookSecretEncrypted, oldKey, newKey)
				if err != nil {
					return fmt.Errorf("rotate-key: project %s webhook: %w", p.Key, err)
				}
				if changed {
					item.updateWebhook = true
					item.nextWebhookCT = rot
				}
			}
		}
		if item.updateGit || item.updateWebhook {
			plan = append(plan, item)
		}
	}

	type provPlanItem struct {
		envVar, nextCT string
		deleteRow      bool
	}
	provCreds, err := st.ListProviderCredentials(ctx)
	if err != nil {
		return err
	}
	var provPlan []provPlanItem
	for _, c := range provCreds {
		if c.CredentialEncrypted == "" {
			continue
		}
		if *revokeAll {
			provPlan = append(provPlan, provPlanItem{envVar: c.EnvVar, deleteRow: true})
			continue
		}
		rot, changed, err := secret.Reencrypt(c.CredentialEncrypted, oldKey, newKey)
		if err != nil {
			return fmt.Errorf("rotate-key: provider %s: %w", c.EnvVar, err)
		}
		if changed {
			provPlan = append(provPlan, provPlanItem{envVar: c.EnvVar, nextCT: rot})
		}
	}

	if *dryRun {
		fmt.Printf("[dry-run] would update %d project credential(s) and %d provider key(s) to key_id=%s\n", len(plan), len(provPlan), secret.KeyID(newKey))
		return nil
	}

	// Mandatory pre-rotation VACUUM INTO backup.
	backupPath := filepath.Join(*dataDir, fmt.Sprintf("cadence.pre-rotate-%s.db", time.Now().UTC().Format("20060102T150405Z")))
	escaped := strings.ReplaceAll(backupPath, "'", "''")
	if _, err := st.DB().ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		return fmt.Errorf("rotate-key: pre-rotation backup failed: %w", err)
	}
	_ = os.Chmod(backupPath, 0o600)

	tx, err := st.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, item := range plan {
		if item.updateGit {
			if _, err := tx.ExecContext(ctx, `UPDATE projects SET git_credential_encrypted = ?, updated_at = ? WHERE id = ?`, item.nextGitCT, now, item.id); err != nil {
				return err
			}
		}
		if item.updateWebhook {
			if _, err := tx.ExecContext(ctx, `UPDATE projects SET webhook_secret_encrypted = ?, updated_at = ? WHERE id = ?`, item.nextWebhookCT, now, item.id); err != nil {
				return err
			}
		}
	}
	for _, item := range provPlan {
		if item.deleteRow {
			if _, err := tx.ExecContext(ctx, `DELETE FROM provider_credentials WHERE env_var = ?`, item.envVar); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE provider_credentials SET credential_encrypted = ?, updated_at = ? WHERE env_var = ?`, item.nextCT, now, item.envVar); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	// If local key file mode (env var not overriding), atomically write new credential.key.
	if os.Getenv(secret.CredentialKeyEnv) == "" {
		tmp, err := os.CreateTemp(*dataDir, ".credential.key.*")
		if err != nil {
			return err
		}
		tmpPath := tmp.Name()
		_ = tmp.Chmod(0o600)
		_, _ = tmp.WriteString(secret.EncodeKey(newKey))
		_ = tmp.Close()
		if err := os.Rename(tmpPath, filepath.Join(*dataDir, secret.CredentialKeyFileName)); err != nil {
			return err
		}
	}

	fmt.Printf("Rotated %d project credential(s) and %d provider key(s) to key_id=%s (backup: %s)\n", len(plan), len(provPlan), secret.KeyID(newKey), backupPath)
	return nil
}

// loadExistingKeyOnly deliberately never auto-creates a key (so self-test / rotate catch missing keys).
func loadExistingKeyOnly(dataDir string) ([]byte, error) {
	if env := os.Getenv(secret.CredentialKeyEnv); env != "" {
		return secret.DecodeKey(env)
	}
	path := filepath.Join(dataDir, secret.CredentialKeyFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, secret.ErrNoKey
		}
		return nil, err
	}
	return secret.DecodeKey(string(data))
}
