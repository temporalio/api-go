package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func resolveProtoRoot(t *testing.T, repoRoot string) string {
	t.Helper()
	if env := os.Getenv("PROTO_ROOT"); env != "" {
		if filepath.IsAbs(env) {
			return filepath.Clean(env)
		}
		if _, err := os.Stat(env); err == nil {
			abs, err := filepath.Abs(env)
			if err != nil {
				t.Fatal(err)
			}
			return abs
		}
		candidate := filepath.Join(repoRoot, env)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		t.Fatalf("PROTO_ROOT=%q does not exist relative to cwd or repo root %q", env, repoRoot)
	}
	return filepath.Join(repoRoot, "proto", "api")
}

func stageRootModule(t *testing.T, src, dst string) {
	t.Helper()
	excludedTop := map[string]bool{
		".git":                  true,
		"proto":                 true,
		".gobincache":           true,
		".go-helpers-installed": true,
	}
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == src {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		top := strings.Split(filepath.ToSlash(rel), "/")[0]
		if excludedTop[top] || strings.HasPrefix(top, ".tmp.") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("stage root module: %v", err)
	}
}

func stripBuildHeader(src []byte) []byte {
	lines := strings.Split(string(src), "\n")
	i := 0
	for i < len(lines) {
		trimmed := strings.TrimSuffix(lines[i], "\r")
		if strings.HasPrefix(trimmed, "//go:build ") || strings.HasPrefix(trimmed, "// +build ") {
			i++
			for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
				i++
			}
			continue
		}
		break
	}
	return []byte(strings.Join(lines[i:], "\n"))
}

func TestAPINextProxy(t *testing.T) {
	// Test the isolated copy even when the parent command is run in a Go workspace.
	t.Setenv("GOWORK", "off")
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	protoRoot := resolveProtoRoot(t, root)
	stage := t.TempDir()
	stageRootModule(t, root, stage)

	run := func(dir, name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, output)
		}
	}

	descDir := t.TempDir()
	stableDescriptorPath := filepath.Join(descDir, "descriptor_set_stable.pb")
	draftDescriptorPath := filepath.Join(descDir, "descriptor_set_draft.pb")
	run(stage, "go", "run", "./cmd/protogen",
		"--root="+filepath.Join(protoRoot, "temporal", "api"),
		"-I="+protoRoot,
		"--output="+descDir,
		"--no-rewrite-enum-const",
		"--no-rewrite-enum-string",
		"--no-strip-version",
		"--output-descriptor="+stableDescriptorPath,
	)
	run(stage, "go", "run", "./cmd/protogen",
		"--root="+filepath.Join(protoRoot, "temporal", "api_next"),
		"-I="+protoRoot,
		"--output="+descDir,
		"--no-rewrite-enum-const",
		"--no-rewrite-enum-string",
		"--no-strip-version",
		"--output-descriptor="+draftDescriptorPath,
	)

	raw, err := os.ReadFile(draftDescriptorPath)
	if err != nil {
		t.Fatalf("read ephemeral draft descriptor set: %v", err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	field := func(name string, number int32, typ string) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{
			Name: proto.String(name), Number: proto.Int32(number),
			Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Type:  descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(), TypeName: proto.String(typ),
		}
	}
	feature := func(value string) []byte {
		return protowire.AppendString(protowire.AppendTag(nil, 98008, protowire.BytesType), value)
	}
	var input string
	for _, file := range set.File {
		if file.GetPackage() != "temporal.api.update.v1" {
			continue
		}
		input = file.GetName()
		subtype := &descriptorpb.DescriptorProto{
			Name: proto.String("DraftPayloadSubtype"), Options: &descriptorpb.MessageOptions{},
			Field: []*descriptorpb.FieldDescriptorProto{
				field("payload", 1, ".temporal.api.common.v1.Payload"),
				field("payloads", 2, ".temporal.api.common.v1.Payloads"),
				field("failure", 3, ".temporal.api.failure.v1.Failure"),
				field("cycle", 4, ".temporal.api.update.v1.DraftPayloadCycle"),
				field("nested", 5, ".temporal.api.update.v1.DraftPayloadSubtype.Nested"),
			},
			NestedType: []*descriptorpb.DescriptorProto{{
				Name: proto.String("Nested"), Field: []*descriptorpb.FieldDescriptorProto{field("payload", 1, ".temporal.api.common.v1.Payload")},
			}},
		}
		subtype.Options.ProtoReflect().SetUnknown(feature("message-feature"))
		file.MessageType = append(file.MessageType, subtype, &descriptorpb.DescriptorProto{
			Name: proto.String("DraftPayloadCycle"), Field: []*descriptorpb.FieldDescriptorProto{field("back", 1, ".temporal.api.update.v1.DraftPayloadSubtype")},
		})
		for _, message := range file.MessageType {
			if message.GetName() == "Request" {
				f := field("draft_payload", 100, ".temporal.api.update.v1.DraftPayloadSubtype")
				f.Options = &descriptorpb.FieldOptions{}
				f.Options.ProtoReflect().SetUnknown(feature("field-feature"))
				message.Field = append(message.Field, f)
			}
		}
	}
	if input == "" {
		t.Fatal("update descriptors missing")
	}
	raw, err = proto.Marshal(&set)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(draftDescriptorPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	helper := filepath.Join(t.TempDir(), "protoc-gen-go-helpers")
	run(root, "go", "build", "-o", helper, "./cmd/protoc-gen-go-helpers")

	generated := t.TempDir()
	run(stage, "protoc", "--descriptor_set_in="+draftDescriptorPath,
		"--plugin=protoc-gen-go-helpers="+helper,
		"--go_out=paths=source_relative:"+generated,
		"--go-helpers_out=paths=source_relative,draft_omission=true:"+generated,
		input,
	)

	// Stage untagged stable counterparts + protoc's draft outputs and tag via cmd/prototag.
	stableUpdateStage := t.TempDir()
	draftUpdateStage := t.TempDir()
	if err := os.MkdirAll(filepath.Join(stableUpdateStage, "update/v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(draftUpdateStage, "update/v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, stableName := range []string{"message.pb.go", "message.go-helpers.pb.go"} {
		content, err := os.ReadFile(filepath.Join(stage, "update/v1", stableName))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stableUpdateStage, "update/v1", stableName), stripBuildHeader(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(generated, filepath.Dir(input)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		content, err := os.ReadFile(filepath.Join(generated, filepath.Dir(input), entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(draftUpdateStage, "update/v1", entry.Name()), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(stage, "go", "run", "./cmd/prototag", "apply",
		"--stable", stableUpdateStage,
		"--draft", draftUpdateStage,
		"--out", stage,
	)

	// Keep proxy staging dirs under stage so golang.org/x/tools/imports resolves stage/go.mod.
	proxyStageRoot := filepath.Join(stage, ".tmp.proxy")
	proxyStable := filepath.Join(proxyStageRoot, "stable")
	proxyDraft := filepath.Join(proxyStageRoot, "draft")
	generatorDir := filepath.Join(stage, "cmd/proxygenerator")

	run(generatorDir, "go", "run", "./",
		"-descriptorPath="+stableDescriptorPath,
		"-outDir="+proxyStable,
	)
	run(generatorDir, "go", "run", "./",
		"-tags=temporal_draft_unstable",
		"-descriptorPath="+draftDescriptorPath,
		"-outDir="+proxyDraft,
	)

	proxyOut := filepath.Join(stage, "proxy")
	run(stage, "go", "run", "./cmd/prototag", "apply",
		"--stable", proxyStable,
		"--draft", proxyDraft,
		"--out", proxyOut,
	)

	regression, err := os.ReadFile("testdata/api_next_proxy_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "update/v1/proxy_regression_test.go"), regression, 0o644); err != nil {
		t.Fatal(err)
	}

	run(stage, "go", "test", "-tags", "temporal_draft_unstable", "./update/v1", "-run", "TestDraftPayloadVisitors", "-count=1")

	// Freshness check must pass on freshly applied proxy outputs.
	run(stage, "go", "run", "./cmd/prototag", "verify",
		"--stable", proxyStable,
		"--draft", proxyDraft,
		"--out", proxyOut,
	)

	// Mutating any generated draft proxy artifact must fail verify.
	for _, artifact := range []string{"interceptor_draft.go", "service_draft.go", "request_header_draft.go"} {
		t.Run(artifact, func(t *testing.T) {
			path := filepath.Join(proxyOut, artifact)
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(append([]byte{}, original...), []byte("\n// stale\n")...), 0o644); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(path, original, 0o644); err != nil {
					t.Error(err)
				}
			}()
			cmd := exec.Command("go", "run", "./cmd/prototag", "verify",
				"--stable", proxyStable,
				"--draft", proxyDraft,
				"--out", proxyOut,
			)
			cmd.Dir = stage
			if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), artifact) {
				t.Fatalf("stale %s verification: %v\n%s", artifact, err, output)
			}
		})
	}

	// An unexpected extra *_draft.go file in proxy/ must also fail verify.
	t.Run("unexpected_extra_draft", func(t *testing.T) {
		extraPath := filepath.Join(proxyOut, "extra_draft.go")
		if err := os.WriteFile(extraPath, []byte("//go:build temporal_draft_unstable\n\npackage proxy\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.Remove(extraPath); err != nil {
				t.Error(err)
			}
		}()
		cmd := exec.Command("go", "run", "./cmd/prototag", "verify",
			"--stable", proxyStable,
			"--draft", proxyDraft,
			"--out", proxyOut,
		)
		cmd.Dir = stage
		if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "extra_draft.go") {
			t.Fatalf("unexpected extra_draft.go verification: %v\n%s", err, output)
		}
	})
}
