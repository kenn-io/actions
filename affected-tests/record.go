package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

// recordPrefix starts the name of every artifact that holds a record.
const recordPrefix = "affected-tests-"

// record is what one test job leaves behind for gather.
type record struct {
	Version         int      `json:"version"`
	Run             string   `json:"run"`
	Attempt         string   `json:"attempt"`
	Commit          string   `json:"commit"`
	Variant         string   `json:"variant"`
	Suite           string   `json:"suite"`
	SelectedSeconds float64  `json:"selected_seconds"`
	SkippedSeconds  float64  `json:"skipped_seconds"`
	Failed          []string `json:"failed"`
	Missed          []string `json:"missed"`
	SkippedPackages []string `json:"skipped_packages"`
}

func writeRecord(name string, r record) error {
	r.Version = 1
	r.Run, r.Attempt = os.Getenv("GITHUB_RUN_ID"), os.Getenv("GITHUB_RUN_ATTEMPT")
	r.Commit = os.Getenv("GITHUB_SHA")
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return os.WriteFile(name, append(data, '\n'), 0o600)
}

type artifact struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Expired   bool      `json:"expired"`
	CreatedAt time.Time `json:"created_at"`
}

// runGather downloads the records of a repository and adds them up. It keeps
// each download, so a later call fetches only what is new and still counts what
// GitHub has deleted.
func runGather(ctx context.Context, args []string) error {
	flags := pflag.NewFlagSet("gather", pflag.ContinueOnError)
	repo := flags.String("repo", "", "Repository, as owner/name")
	since := flags.String("since", "", "Oldest day to include, as YYYY-MM-DD")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *repo == "" || flags.NArg() != 1 {
		return errors.New(usage)
	}
	oldest, err := time.Parse(time.DateOnly, *since)
	if err != nil {
		return fmt.Errorf("parse --since: %w", err)
	}
	dir := filepath.Join(flags.Arg(0), strings.ReplaceAll(*repo, "/", "-"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	artifacts, err := listRecords(ctx, *repo, oldest)
	if err != nil {
		return err
	}
	for _, a := range artifacts {
		name := filepath.Join(dir, cacheName(a))
		if _, err := os.Stat(name); err == nil {
			continue
		}
		data, err := gh(ctx, fmt.Sprintf("repos/%s/actions/artifacts/%d/zip", *repo, a.ID))
		if err != nil {
			return fmt.Errorf("artifact %s: %w", a.Name, err)
		}
		if err := os.WriteFile(name, data, 0o600); err != nil {
			// A partial file must not look like a finished download.
			return fmt.Errorf("save artifact %s: %w", a.Name, errors.Join(err, os.Remove(name)))
		}
	}
	records, err := cachedRecords(dir, oldest)
	if err != nil {
		return err
	}
	total(os.Stdout, records)
	return nil
}

const cacheTime = "20060102T150405Z"

// cacheName puts the creation time first, because GitHub forgets it once the
// artifact expires.
func cacheName(a artifact) string {
	return fmt.Sprintf("%s-%d.zip", a.CreatedAt.UTC().Format(cacheTime), a.ID)
}

// cachedRecords reads every saved record since oldest, including those GitHub
// no longer keeps.
func cachedRecords(dir string, oldest time.Time) ([]record, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.zip"))
	if err != nil {
		return nil, err
	}
	var records []record
	for _, name := range names {
		stamp, _, _ := strings.Cut(filepath.Base(name), "-")
		created, err := time.Parse(cacheTime, stamp)
		if err != nil {
			return nil, fmt.Errorf("saved record %s: %w", name, err)
		}
		if created.Before(oldest) {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		r, err := readRecord(data)
		if err != nil {
			return nil, fmt.Errorf("saved record %s: %w", name, err)
		}
		records = append(records, r)
	}
	return records, nil
}

// listRecords reads newest first and stops at the first page older than oldest.
func listRecords(ctx context.Context, repo string, oldest time.Time) ([]artifact, error) {
	var found []artifact
	for page := 1; ; page++ {
		data, err := gh(ctx, fmt.Sprintf("repos/%s/actions/artifacts?per_page=100&page=%d", repo, page))
		if err != nil {
			return nil, err
		}
		var list struct {
			Artifacts []artifact `json:"artifacts"`
		}
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, fmt.Errorf("parse artifact list: %w", err)
		}
		for _, a := range list.Artifacts {
			if strings.HasPrefix(a.Name, recordPrefix) && !a.Expired && !a.CreatedAt.Before(oldest) {
				found = append(found, a)
			}
		}
		if n := len(list.Artifacts); n < 100 || list.Artifacts[n-1].CreatedAt.Before(oldest) {
			return found, nil
		}
	}
}

func gh(ctx context.Context, path string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", "api", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh api %s: %w: %s", path, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func readRecord(data []byte) (record, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return record{}, err
	}
	if len(z.File) != 1 {
		return record{}, fmt.Errorf("want one file, got %d", len(z.File))
	}
	f, err := z.File[0].Open()
	if err != nil {
		return record{}, err
	}
	defer f.Close()
	var r record
	if err := json.NewDecoder(f).Decode(&r); err != nil {
		return record{}, err
	}
	if r.Version != 1 {
		return record{}, fmt.Errorf("unknown record version %d", r.Version)
	}
	return r, nil
}

func total(w io.Writer, records []record) {
	runs := map[string]bool{}
	var selected, skipped float64
	failed := 0
	missed := map[string][]string{}
	for _, r := range records {
		runs[r.Run] = true
		selected += r.SelectedSeconds
		skipped += r.SkippedSeconds
		failed += len(r.Failed)
		for _, m := range r.Missed {
			missed[m] = append(missed[m], fmt.Sprintf("run %s attempt %s, %s", r.Run, r.Attempt, r.Suite))
		}
	}
	fmt.Fprintf(w, "%d runs, %d test jobs\n", len(runs), len(records))
	if all := selected + skipped; all > 0 {
		fmt.Fprintf(w, "Selection would have run %.0f%% of %.0f minutes of test time\n", 100*selected/all, all/60)
	}
	fmt.Fprintf(w, "%d failures, of which selection would have missed %d different ones\n", failed, len(missed))
	for _, name := range slices.Sorted(maps.Keys(missed)) {
		fmt.Fprintf(w, "  %s: %s\n", name, strings.Join(missed[name], "; "))
	}
}
