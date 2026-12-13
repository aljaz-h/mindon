package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"math/big"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/config"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// resetPassword is the way back in for whoever runs the server: it sets a
// temporary password (to be replaced at the next sign-in), optionally turns
// off two-factor sign-in, and lists accounts when no username is given.
//
//	docker exec mindon mindon reset-password admin
//	docker exec mindon mindon reset-password --disable-2fa admin
func resetPassword(args []string) error {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	no2FA := fs.Bool("disable-2fa", false, "also turn off two-factor sign-in")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(nil)
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()
	if fs.NArg() != 1 {
		users, err := st.ListUsers(ctx)
		if err != nil {
			return err
		}
		fmt.Println("usage: mindon reset-password [--disable-2fa] USERNAME\n\naccounts:")
		for _, u := range users {
			fmt.Printf("  %-30s %s\n", u.Username, u.Role)
		}
		return errors.New("name the account to reset")
	}
	u, err := st.UserByLogin(ctx, fs.Arg(0))
	if err != nil {
		return fmt.Errorf("no account %q: run without a name to list them", fs.Arg(0))
	}
	pw, err := temporaryPassword()
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	if err := st.SetPassword(ctx, u.ID, hash, "", true); err != nil {
		return err
	}
	if *no2FA {
		if err := st.DisableTOTP(ctx, u.ID); err != nil {
			return err
		}
	}
	_ = st.AddAudit(ctx, store.AuditEntry{UserEmail: "command line", Action: "user.reset", Target: u.Username,
		Detail: fmt.Sprintf("password=true two-factor-off=%t", *no2FA), OK: true})
	fmt.Printf("Temporary password for %s: %s\nSign in with it and choose a new one. Their other sessions were signed out.\n", u.Username, pw)
	if *no2FA {
		fmt.Println("Two-factor sign-in is off; turn it on again under Settings → Account.")
	}
	return nil
}

// temporaryPassword is 16 characters without look-alikes (0/O, 1/l/I).
func temporaryPassword() (string, error) {
	const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 16)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b), nil
}
