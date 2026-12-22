package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// loadOrCreateKey returns the 32-byte Ed25519 seed at path, creating it
// (mode 0600) when it does not exist yet.
func loadOrCreateKey(path string, create bool) ([]byte, error) {
	seed, err := os.ReadFile(path)
	if err == nil {
		if len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("key %s is %d bytes, want %d", path, len(seed), ed25519.SeedSize)
		}
		return seed, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || !create {
		return nil, err
	}
	seed = make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, seed, 0o600); err != nil {
		return nil, err
	}
	return seed, nil
}

func publicKeyHex(seed []byte) string {
	return hex.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
}

func cmdKeygen(args []string) error {
	fl := flag.NewFlagSet("keygen", flag.ExitOnError)
	keyPath := fl.String("key", "connector.key", "key file to create (kept if it exists)")
	_ = fl.Parse(args)
	seed, err := loadOrCreateKey(*keyPath, true)
	if err != nil {
		return err
	}
	fmt.Println(publicKeyHex(seed))
	return nil
}
