// Command releasesign signs a release's SHA256SUMS and checks the signature. CI runs it; it is
// not shipped. See AGENTS.md "Releases".
//
//	releasesign sign   -version v0.1.90 -sums dist/SHA256SUMS -out dist/SHA256SUMS.sig
//	releasesign verify -version v0.1.90 -sums dist/SHA256SUMS -sig dist/SHA256SUMS.sig [-key current]
//
// sign reads the base64 Ed25519 seed from OUTPOST_RELEASE_SIGNING_KEY and refuses a key the
// agent does not trust. verify checks against the keys built into the agent (-key narrows it
// to one of them by name).
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

// EnvKey holds the signing key: the base64 of a 32-byte Ed25519 seed.
const EnvKey = "OUTPOST_RELEASE_SIGNING_KEY"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: releasesign sign|verify -version V -sums FILE ...")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "sign":
		err = sign(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "releasesign:", err)
		os.Exit(1)
	}
}

// seedKey turns the secret into a key, and refuses one the agent would not accept.
func seedKey(secret string) (ed25519.PrivateKey, update.ReleaseKey, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return nil, update.ReleaseKey{}, errors.New(EnvKey + " is not set: releases must be signed")
	}
	seed, err := base64.StdEncoding.DecodeString(secret)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, update.ReleaseKey{}, errors.New(EnvKey + " must be the base64 of a 32-byte Ed25519 seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	pub := key.Public().(ed25519.PublicKey)
	for _, k := range update.ReleaseKeys() {
		if k.Key.Equal(pub) {
			return key, k, nil
		}
	}
	return nil, update.ReleaseKey{}, fmt.Errorf("%s is not a key the agent trusts (%s)", EnvKey, update.Fingerprint(pub))
}

func sign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ExitOnError)
	version := fs.String("version", "", "the release's version")
	sumsPath := fs.String("sums", "", "SHA256SUMS")
	out := fs.String("out", "", "where to write SHA256SUMS.sig")
	_ = fs.Parse(args)
	if _, ok := update.Parse(*version); !ok {
		return fmt.Errorf("-version %q is not a release version", *version)
	}
	if *sumsPath == "" || *out == "" {
		return errors.New("-sums and -out are required")
	}
	key, which, err := seedKey(os.Getenv(EnvKey))
	if err != nil {
		return err
	}
	sums, err := os.ReadFile(*sumsPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, update.Sign(key, *version, sums), 0o644); err != nil {
		return err
	}
	fmt.Printf("signed SHA256SUMS for %s with the %s key (%s)\n", *version, which.Name, update.Fingerprint(which.Key))
	return nil
}

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	version := fs.String("version", "", "the release's version")
	sumsPath := fs.String("sums", "", "SHA256SUMS")
	sigPath := fs.String("sig", "", "SHA256SUMS.sig")
	name := fs.String("key", "", "accept only this built-in key (current, next or recovery)")
	_ = fs.Parse(args)
	sums, err := os.ReadFile(*sumsPath)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(*sigPath)
	if err != nil {
		return err
	}
	keys := update.ReleaseKeys()
	if *name != "" {
		var only []update.ReleaseKey
		for _, k := range keys {
			if k.Name == *name {
				only = append(only, k)
			}
		}
		if only == nil {
			return fmt.Errorf("no built-in key is called %q", *name)
		}
		keys = only
	}
	k, err := update.VerifySums(*version, sums, sig, keys)
	if err != nil {
		return err
	}
	fmt.Printf("SHA256SUMS for %s is signed by the %s key (%s)\n", *version, k.Name, update.Fingerprint(k.Key))
	return nil
}
