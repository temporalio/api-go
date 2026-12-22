package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	stableBuildHeader = "//go:build !temporal_draft_unstable\n\n"
	draftBuildHeader  = "//go:build temporal_draft_unstable\n\n"
)

var draftTwinSuffixes = []string{
	".go-helpers.pb.go",
	".pb.gw.go",
	".pb.mock.go",
	".pb.go",
	".go",
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "prototag: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: prototag <apply|verify> --stable <dir> --draft <dir> --out <dir>")
	}
	subcmd := args[0]
	if subcmd != "apply" && subcmd != "verify" {
		return fmt.Errorf("unknown subcommand %q (expected apply or verify)", subcmd)
	}

	fsFlags := flag.NewFlagSet(subcmd, flag.ContinueOnError)
	var stableDir, draftDir, outDir string
	fsFlags.StringVar(&stableDir, "stable", "", "directory containing untagged stable .go outputs")
	fsFlags.StringVar(&draftDir, "draft", "", "directory containing untagged draft .go outputs")
	fsFlags.StringVar(&outDir, "out", "", "target output directory")
	if err := fsFlags.Parse(args[1:]); err != nil {
		return err
	}
	if fsFlags.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fsFlags.Args())
	}
	if stableDir == "" || draftDir == "" || outDir == "" {
		return errors.New("--stable, --draft, and --out are all required")
	}

	expected, err := computeExpected(stableDir, draftDir)
	if err != nil {
		return err
	}

	switch subcmd {
	case "apply":
		return applyExpected(outDir, expected)
	case "verify":
		return verifyExpected(outDir, expected)
	default:
		return fmt.Errorf("unknown subcommand %q", subcmd)
	}
}

func collectGoFiles(root string) (map[string][]byte, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%q is not a directory", root)
	}

	files := make(map[string][]byte)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := ensureNoBuildConstraints(p, data); err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

func ensureNoBuildConstraints(filePath string, src []byte) error {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, filePath, src, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		return fmt.Errorf("parse header of %q: %w", filePath, err)
	}
	for _, cg := range parsed.Comments {
		if cg.Pos() >= parsed.Package {
			continue
		}
		for _, c := range cg.List {
			for _, rawLine := range strings.Split(c.Text, "\n") {
				line := strings.TrimSuffix(rawLine, "\r")
				if constraint.IsGoBuild(line) || constraint.IsPlusBuild(line) {
					return fmt.Errorf("%s already contains build constraint %q", filePath, strings.TrimSpace(line))
				}
			}
		}
	}
	return nil
}

func draftTwinPath(rel string) (string, error) {
	for _, suffix := range draftTwinSuffixes {
		if strings.HasSuffix(rel, suffix) {
			return rel[:len(rel)-len(suffix)] + "_draft" + suffix, nil
		}
	}
	return "", fmt.Errorf("no matching Go suffix for %q", rel)
}

func prependHeader(header string, content []byte) []byte {
	out := make([]byte, 0, len(header)+len(content))
	out = append(out, header...)
	out = append(out, content...)
	return out
}

func computeExpected(stableDir, draftDir string) (map[string][]byte, error) {
	stableFiles, err := collectGoFiles(stableDir)
	if err != nil {
		return nil, fmt.Errorf("collect stable files: %w", err)
	}
	draftFiles, err := collectGoFiles(draftDir)
	if err != nil {
		return nil, fmt.Errorf("collect draft files: %w", err)
	}

	expected := make(map[string][]byte, len(stableFiles)+len(draftFiles))
	for rel, data := range stableFiles {
		expected[rel] = prependHeader(stableBuildHeader, data)
	}

	draftKeys := sortedKeys(draftFiles)
	for _, rel := range draftKeys {
		data := draftFiles[rel]
		outRel := rel
		if _, hasStable := stableFiles[rel]; hasStable {
			twin, err := draftTwinPath(rel)
			if err != nil {
				return nil, err
			}
			outRel = twin
		}
		if _, collision := expected[outRel]; collision {
			return nil, fmt.Errorf("output path collision at %q", outRel)
		}
		expected[outRel] = prependHeader(draftBuildHeader, data)
	}

	return expected, nil
}

func applyExpected(outDir string, expected map[string][]byte) error {
	for _, rel := range sortedKeys(expected) {
		dst := filepath.Join(outDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("mkdir %q: %w", filepath.Dir(dst), err)
		}
		if err := os.WriteFile(dst, expected[rel], 0o644); err != nil {
			return fmt.Errorf("write %q: %w", dst, err)
		}
	}
	return nil
}

func isGeneratedDraftName(base string) bool {
	if !strings.HasSuffix(base, ".go") {
		return false
	}
	return strings.HasSuffix(base, "_draft.go") ||
		strings.Contains(base, "_draft.") ||
		strings.HasSuffix(base, ".draft.pb.go") ||
		base == "draft.pb.go"
}

func verifyExpected(outDir string, expected map[string][]byte) error {
	info, err := os.Stat(outDir)
	if err != nil {
		return fmt.Errorf("stat output dir %q: %w", outDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("output path %q is not a directory", outDir)
	}

	var errs []error
	for _, rel := range sortedKeys(expected) {
		dst := filepath.Join(outDir, filepath.FromSlash(rel))
		got, err := os.ReadFile(dst)
		if err != nil {
			errs = append(errs, fmt.Errorf("missing or unreadable expected file %s: %w", rel, err))
			continue
		}
		if !bytes.Equal(got, expected[rel]) {
			errs = append(errs, fmt.Errorf("generated file does not match expected output: %s", rel))
		}
	}

	walkErr := filepath.WalkDir(outDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(outDir, p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if _, ok := expected[slashRel]; ok {
			return nil
		}
		if isGeneratedDraftName(path.Base(slashRel)) {
			errs = append(errs, fmt.Errorf("unexpected generated draft file in output dir: %s", slashRel))
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, walkErr)
	}

	return errors.Join(errs...)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
