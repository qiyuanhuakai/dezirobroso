package pilotcheck

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// CreatorFixturesPin is the pinned commit of Inochi2D/example-models.
const CreatorFixturesPin = "cd95dd00ddff63b1f7d2b84a19914c3c70d05945"

// CreatorFixture identifies a pinned upstream Inochi2D Creator .inx fixture.
type CreatorFixture struct {
	Name   string
	Size   int64
	SHA256 string
}

// CreatorSamples holds the pinned Aka and Midori Creator fixtures.
var CreatorSamples = map[string]CreatorFixture{
	"Aka": {
		Name:   "Aka",
		Size:   17731911,
		SHA256: "dbf82ffb86d1c761bca883ad37ec1c47487a447f8104290b459ce60aaee81e0f",
	},
	"Midori": {
		Name:   "Midori",
		Size:   20585829,
		SHA256: "bfa33997dad3b7b94bca3a0dc61241fd5f2464ed9e3d28381bafc8ad5fcc870a",
	},
}

// CreatorFixtureURL returns the upstream media URL for fixture name.
func CreatorFixtureURL(name string) string {
	return fmt.Sprintf("https://media.githubusercontent.com/media/Inochi2D/example-models/%s/%s.inx", CreatorFixturesPin, name)
}

// VerifyCreatorFixture verifies that path has the exact expected byte size and SHA-256 digest.
func VerifyCreatorFixture(path string, expectedSize int64, expectedDigest string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() != expectedSize {
		return fmt.Errorf("Expected unmodified %s from %s. Check for a Git LFS pointer or incomplete file.", filepath.Base(path), CreatorFixturesPin)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if sha256Hex(data) != expectedDigest {
		return fmt.Errorf("Expected unmodified %s from %s. Check for a Git LFS pointer or incomplete file.", filepath.Base(path), CreatorFixturesPin)
	}
	return nil
}

// FetchCreatorFixture downloads fixture into directory if missing and verifies it atomically.
func FetchCreatorFixture(ctx context.Context, directory string, fixture CreatorFixture) (string, error) {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", err
	}
	dstPath := filepath.Join(directory, fixture.Name+".inx")
	if _, err := os.Stat(dstPath); err == nil {
		if err := VerifyCreatorFixture(dstPath, fixture.Size, fixture.SHA256); err != nil {
			return "", err
		}
		return dstPath, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, CreatorFixtureURL(fixture.Name), nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s failed: %s", fixture.Name, resp.Status)
	}
	tempDir, err := os.MkdirTemp(directory, "fetch-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tempDir)
	staged := filepath.Join(tempDir, fixture.Name+".inx")
	out, err := os.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(out, io.LimitReader(resp.Body, fixture.Size+1))
	closeErr := out.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := VerifyCreatorFixture(staged, fixture.Size, fixture.SHA256); err != nil {
		return "", err
	}
	if err := os.Link(staged, dstPath); err != nil {
		if err := os.Rename(staged, dstPath); err != nil {
			return "", err
		}
	}
	return dstPath, nil
}
