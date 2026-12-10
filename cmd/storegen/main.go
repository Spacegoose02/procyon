// Command storegen maintains the community store in store/.
//
//	go run ./cmd/storegen              rebuild store/index.json from store/apps/*.json
//	                                   store/bundles/*.json and store/themes/*.json
//	go run ./cmd/storegen -check       fail if index.json is out of date or a template is invalid
//	go run ./cmd/storegen -convert F   print a Procyon template converted from an Unraid XML
//	                                   or compose file (path or URL), to start a new app
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/bundles"
	"github.com/Spacegoose02/procyon/internal/store"
	"github.com/Spacegoose02/procyon/internal/themes"
)

func main() {
	dir := flag.String("dir", "store", "store folder")
	check := flag.Bool("check", false, "verify instead of writing")
	convert := flag.String("convert", "", "convert an Unraid XML or compose file/URL to a template")
	flag.Parse()

	if *convert != "" {
		data, err := readSource(*convert)
		must(err)
		t, err := store.ParseAny(data, strings.TrimSuffix(filepath.Base(*convert), filepath.Ext(*convert)))
		must(err)
		out, _ := json.MarshalIndent(t, "", "  ")
		fmt.Println(string(out))
		return
	}

	files, err := filepath.Glob(filepath.Join(*dir, "apps", "*.json"))
	must(err)
	sort.Strings(files)
	idx := store.Index{Version: 1}
	seen := map[string]string{}
	var problems []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		must(err)
		var t store.Template
		if err := json.Unmarshal(b, &t); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", f, err))
			continue
		}
		if want := strings.TrimSuffix(filepath.Base(f), ".json"); t.Name != want {
			problems = append(problems, fmt.Sprintf("%s: name %q must match the file name", f, t.Name))
		}
		if prev, ok := seen[t.Name]; ok {
			problems = append(problems, fmt.Sprintf("%s: duplicate name, also in %s", f, prev))
		}
		seen[t.Name] = f
		if err := store.CheckTemplate(t); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", f, err))
		}
		idx.Apps = append(idx.Apps, t)
	}
	bundleIDs, bprob := addBundles(&idx, *dir)
	problems = append(problems, bprob...)
	problems = append(problems, addThemes(&idx, *dir)...)
	if len(problems) > 0 {
		fmt.Fprintln(os.Stderr, strings.Join(problems, "\n"))
		os.Exit(1)
	}
	out, _ := json.MarshalIndent(idx, "", " ")
	out = append(out, '\n')
	path := filepath.Join(*dir, "index.json")
	if *check {
		cur, _ := os.ReadFile(path)
		if !bytes.Equal(cur, out) {
			fmt.Fprintln(os.Stderr, "store/index.json is out of date: run go run ./cmd/storegen")
			os.Exit(1)
		}
		fmt.Printf("store OK: %d apps, %d bundles, %d themes\n", len(idx.Apps), bundleIDs, len(idx.Themes))
		return
	}
	must(os.WriteFile(path, out, 0o644))
	fmt.Printf("wrote %s with %d apps, %d bundles and %d themes\n", path, len(idx.Apps), bundleIDs, len(idx.Themes))
}

// addBundles validates the community bundles in store/bundles/*.json the way
// Procyon does when it loads them, and adds them to the index.
func addBundles(idx *store.Index, dir string) (int, []string) {
	files, err := filepath.Glob(filepath.Join(dir, "bundles", "*.json"))
	must(err)
	sort.Strings(files)
	builtin, err := bundles.Builtin()
	must(err)
	taken := map[string]string{}
	for _, b := range builtin {
		taken[b.ID] = "a built-in bundle"
	}
	var problems []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		must(err)
		var b bundles.Bundle
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields() // catch misspelled keys
		if err := dec.Decode(&b); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", f, err))
			continue
		}
		if want := strings.TrimSuffix(filepath.Base(f), ".json"); b.ID != want {
			problems = append(problems, fmt.Sprintf("%s: id %q must match the file name", f, b.ID))
		}
		if prev, ok := taken[b.ID]; ok {
			problems = append(problems, fmt.Sprintf("%s: id %s is already used by %s", f, b.ID, prev))
		}
		taken[b.ID] = f
		if _, err := bundles.ParseCommunity("storegen", raw); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", f, err))
			continue
		}
		var buf bytes.Buffer
		must(json.Compact(&buf, raw))
		idx.Bundles = append(idx.Bundles, json.RawMessage(buf.Bytes()))
	}
	return len(idx.Bundles), problems
}

// addThemes validates the community themes in store/themes/*.json the way
// Procyon does when it loads them, and adds them to the index.
func addThemes(idx *store.Index, dir string) []string {
	files, err := filepath.Glob(filepath.Join(dir, "themes", "*.json"))
	must(err)
	sort.Strings(files)
	builtin, err := themes.Builtin()
	must(err)
	taken := map[string]string{}
	for _, t := range builtin {
		taken[t.ID] = "a built-in theme"
	}
	var problems []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		must(err)
		t, err := themes.Parse(raw)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", f, err))
			continue
		}
		if want := strings.TrimSuffix(filepath.Base(f), ".json"); t.ID != want {
			problems = append(problems, fmt.Sprintf("%s: id %q must match the file name", f, t.ID))
		}
		if prev, ok := taken[t.ID]; ok {
			problems = append(problems, fmt.Sprintf("%s: id %s is already used by %s", f, t.ID, prev))
		}
		taken[t.ID] = f
		var buf bytes.Buffer
		must(json.Compact(&buf, raw))
		idx.Themes = append(idx.Themes, json.RawMessage(buf.Bytes()))
	}
	return problems
}

func readSource(s string) ([]byte, error) {
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		c := &http.Client{Timeout: 30 * time.Second}
		resp, err := c.Get(store.RawURL(s))
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("GET %s: %s", s, resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	}
	return os.ReadFile(s)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
