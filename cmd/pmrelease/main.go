// Command pmrelease prepares signed release files for the maintainer.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"projectmanager/internal/update"
)

const configPath = "internal/update/release.json"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "pmrelease:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: pmrelease keygen | check | manifest")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	key := flags.String("key", filepath.Join(home, ".projectmanager-release", "signing.key"), "private key file")
	var version, notes, dir string
	targets := allTargets
	switch args[0] {
	case "keygen":
	case "manifest":
		flags.StringVar(&notes, "notes", "", "release notes file")
		flags.StringVar(&dir, "dir", "", "release asset folder")
		flags.StringVar(&targets, "targets", allTargets, "systems of this release, as os/arch separated by spaces")
		fallthrough
	case "check":
		flags.StringVar(&version, "version", "", "semantic version")
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	config := update.Embedded()
	if args[0] == "keygen" {
		return keygen(*key, config)
	}
	if !update.ValidVersion(version) {
		return errors.New("--version must be a semantic version without a v prefix")
	}
	private, public, err := signingKey(*key, config)
	if err != nil || args[0] == "check" {
		return err
	}
	if notes == "" || dir == "" {
		return errors.New("manifest requires --notes FILE and --dir DIR")
	}
	return manifest(version, notes, dir, targets, private, public)
}

const allTargets = "darwin/arm64 darwin/amd64 windows/amd64"

func keygen(path string, config update.Config) error {
	if _, err := os.Stat(configPath); err != nil {
		return fmt.Errorf("run keygen from the source root: %w", err)
	}
	if config.PublicKey != "" {
		return errors.New("release.json already has a public key")
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, base64.StdEncoding.EncodeToString(private.Seed()))
	if err := errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	config.PublicKey = base64.StdEncoding.EncodeToString(public)
	data, err := json.Marshal(config)
	if err == nil {
		err = writeAtomic(configPath, append(data, '\n'))
	}
	if err != nil {
		return fmt.Errorf("update release.json (%w); the private key is saved at %s", err, path)
	}
	fmt.Printf("Back up the private signing key at %s securely, then commit %s.\n", path, configPath)
	return nil
}

func signingKey(path string, config update.Config) (ed25519.PrivateKey, ed25519.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read private signing key: %w", err)
	}
	seed, err := base64.StdEncoding.DecodeString(string(trimNewline(data)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, nil, errors.New("invalid private signing key")
	}
	private := ed25519.NewKeyFromSeed(seed)
	public, err := config.Key()
	if err != nil || !public.Equal(private.Public()) {
		return nil, nil, errors.New("private signing key does not match release.json")
	}
	return private, public, nil
}

func trimNewline(data []byte) []byte {
	for len(data) > 0 && (data[len(data)-1] == '\n' || data[len(data)-1] == '\r') {
		data = data[:len(data)-1]
	}
	return data
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pmrelease-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Chmod(0644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func readNotes(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, update.MaxManifest+1))
}

func manifest(version, notesPath, dir, targets string, key ed25519.PrivateKey, public ed25519.PublicKey) error {
	notes, err := readNotes(notesPath)
	if err != nil {
		return err
	}
	m := update.Manifest{Version: version, Published: time.Now().UTC().Format(time.RFC3339), Notes: string(notes)}
	chosen := strings.Fields(targets)
	if len(chosen) == 0 {
		return errors.New("--targets names no system")
	}
	for _, t := range chosen {
		if !slices.Contains(strings.Fields(allTargets), t) {
			return fmt.Errorf("unknown target %q", t)
		}
		var target struct{ os, arch, suffix string }
		target.os, target.arch, _ = strings.Cut(t, "/")
		if target.os == "windows" {
			target.suffix = ".exe"
		}
		name := "pm-" + target.os + "-" + target.arch + target.suffix
		hash := sha256.New()
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		n, err := io.Copy(hash, io.LimitReader(f, update.MaxFile+1))
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		m.Files = append(m.Files, update.File{OS: target.os, Arch: target.arch, Name: name, Size: n, SHA256: fmt.Sprintf("%x", hash.Sum(nil))})
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	signature := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, data)) + "\n")
	for _, asset := range []struct {
		name string
		data []byte
	}{{update.ManifestName, data}, {update.SignatureName, signature}} {
		if err := writeAtomic(filepath.Join(dir, asset.name), asset.data); err != nil {
			return err
		}
	}
	// Verify the exact bytes written for upload.
	body, err := os.ReadFile(filepath.Join(dir, update.ManifestName))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(filepath.Join(dir, update.SignatureName))
	if err != nil {
		return err
	}
	_, err = update.Verify(body, sig, public)
	return err
}
