package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/Aparnap2/flowguard/internal/auth"
	"github.com/Aparnap2/flowguard/internal/config"
	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/secret"
	"github.com/Aparnap2/flowguard/internal/storage"
)

func runAdmin(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: flowguard admin <create|rotate-key>")
	}
	switch args[0] {
	case "create":
		return runAdminCreate(args[1:])
	case "rotate-key":
		return runAdminRotateKey()
	default:
		return errors.New("usage: flowguard admin <create|rotate-key>")
	}
}

func runAdminRotateKey() error {
	oldHex := strings.TrimSpace(os.Getenv("FLOWGUARD_OLD_ENCRYPTION_KEY"))
	newHex := strings.TrimSpace(os.Getenv("FLOWGUARD_NEW_ENCRYPTION_KEY"))
	if oldHex == "" || newHex == "" {
		return errors.New("FLOWGUARD_OLD_ENCRYPTION_KEY and FLOWGUARD_NEW_ENCRYPTION_KEY (64 hex chars each) are required")
	}
	oldKey, err := hex.DecodeString(oldHex)
	if err != nil {
		return fmt.Errorf("decode FLOWGUARD_OLD_ENCRYPTION_KEY: %w", err)
	}
	newKey, err := hex.DecodeString(newHex)
	if err != nil {
		return fmt.Errorf("decode FLOWGUARD_NEW_ENCRYPTION_KEY: %w", err)
	}
	oldBox, err := secret.New(oldKey)
	if err != nil {
		return err
	}
	newBox, err := secret.New(newKey)
	if err != nil {
		return err
	}
	return withStore(func(ctx context.Context, _ config.Config, store *storage.Store) error {
		count, rErr := store.RotateInstanceAPIKeys(ctx, oldBox, newBox)
		if rErr != nil {
			return rErr
		}
		fmt.Printf("rotated %d n8n instance secret(s); update FLOWGUARD_ENCRYPTION_KEY and restart FlowGuard\n", count)
		return nil
	})
}

func runAdminCreate(args []string) error {
	fs := flag.NewFlagSet("admin create", flag.ContinueOnError)
	email := fs.String("email", "", "account email (required)")
	name := fs.String("name", "", "display name")
	role := fs.String("role", string(domain.RoleOwner), "role: owner, admin, member, viewer")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*email) == "" {
		return errors.New("--email is required")
	}
	parsedRole := domain.Role(strings.ToLower(strings.TrimSpace(*role)))
	if !parsedRole.Valid() {
		return fmt.Errorf("invalid role %q", *role)
	}

	password, err := readPassword()
	if err != nil {
		return err
	}
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}

	return withStore(func(ctx context.Context, cfg config.Config, store *storage.Store) error {
		user, err := store.CreateUser(ctx, storage.CreateUserParams{
			Email:        strings.ToLower(strings.TrimSpace(*email)),
			PasswordHash: hash,
			DisplayName:  strings.TrimSpace(*name),
			Role:         parsedRole,
			Audit: domain.AuditEvent{
				Action:     "user.created",
				TargetType: "user",
				Metadata:   storage.MarshalMetadata(map[string]any{"source": "cli", "role": string(parsedRole)}),
			},
		})
		if err != nil {
			return err
		}
		fmt.Printf("created %s (%s) with role %s\n", user.Email, user.ID, user.Role)
		return nil
	})
}

// readPassword reads a password from the terminal without echo, or from stdin
// when piped.
func readPassword() (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "Password: ")
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		return string(raw), nil
	}
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("read password from stdin: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}
