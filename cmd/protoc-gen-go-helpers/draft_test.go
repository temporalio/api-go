package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/gofeaturespb"
	"google.golang.org/protobuf/types/pluginpb"

	"go.temporal.io/api/cmd/protoc-gen-go-helpers/testprotos/draft/child"
	"go.temporal.io/api/cmd/protoc-gen-go-helpers/testprotos/draft/parent"
)

type omitter interface{ OmitDraftFields(func(string) bool) }

func TestOmitFixtures(t *testing.T) {
	leaf := func() *child.Leaf { return &child.Leaf{Stable: "stable", A: "a", B: "b"} }
	for _, features := range [][]string{nil, {"feature-a"}, {"feature-b"}, {"feature-a", "feature-b"}} {
		t.Run(strings.Join(features, "+"), func(t *testing.T) {
			enabled := func(s string) bool {
				for _, f := range features {
					if s == f {
						return true
					}
				}
				return false
			}
			m := &parent.Root{Stable: "root", Gated: leaf(), List: []*child.Leaf{nil, leaf()}, Map: map[string]*child.Leaf{"nil": nil, "leaf": leaf()}, Optional: proto.Int32(0), Choice: &parent.Root_A{A: 0}, Nested: &parent.Root_Nested{Leaf: leaf()}, Names: []string{"name"}, Counts: map[string]int32{"count": 1}}
			expectedLeaf := &child.Leaf{Stable: "stable"}
			if enabled("feature-a") {
				expectedLeaf.A = "a"
			}
			if enabled("feature-b") {
				expectedLeaf.B = "b"
			}
			expected := &parent.Root{Stable: "root", List: []*child.Leaf{nil, proto.Clone(expectedLeaf).(*child.Leaf)}, Map: map[string]*child.Leaf{"nil": nil, "leaf": proto.Clone(expectedLeaf).(*child.Leaf)}, Nested: &parent.Root_Nested{Leaf: proto.Clone(expectedLeaf).(*child.Leaf)}}
			if enabled("feature-a") {
				expected.Gated = proto.Clone(expectedLeaf).(*child.Leaf)
				expected.Optional = proto.Int32(0)
				expected.Choice = &parent.Root_A{A: 0}
			}
			if enabled("feature-b") {
				expected.Names = []string{"name"}
				expected.Counts = map[string]int32{"count": 1}
			}
			originalLeaf := m.List[1]
			m.OmitDraftFields(enabled)
			require.True(t, proto.Equal(expected, m), "expected %v, got %v", expected, m)
			require.Same(t, originalLeaf, m.List[1])
			m.OmitDraftFields(enabled)
			require.True(t, proto.Equal(expected, m))
			m.Choice = &parent.Root_Leaf{Leaf: leaf()}
			m.OmitDraftFields(enabled)
			require.True(t, proto.Equal(expectedLeaf, m.GetLeaf()))
			m.Choice = &parent.Root_StableChoice{StableChoice: "stable"}
			m.OmitDraftFields(enabled)
			require.Equal(t, "stable", m.GetStableChoice())
			m.Choice = (*parent.Root_Leaf)(nil)
			require.NotPanics(t, func() { m.OmitDraftFields(enabled) })
			m.Choice = (*parent.Root_A)(nil)
			m.OmitDraftFields(enabled)
			if !enabled("feature-a") {
				require.Nil(t, m.Choice)
			}
		})
	}
	var nilRoot *parent.Root
	require.NotPanics(t, func() { nilRoot.OmitDraftFields(func(string) bool { return false }) })
	_, ok := any(&child.Stable{}).(omitter)
	require.False(t, ok)
	recursive := &parent.Ancestor{Child: &parent.CycleA{B: &parent.CycleB{A: &parent.CycleA{B: &parent.CycleB{Leaf: leaf()}}, Leaf: leaf()}}}
	recursive.OmitDraftFields(func(string) bool { return false })
	require.Equal(t, &child.Leaf{Stable: "stable"}, recursive.Child.B.Leaf)
	require.Equal(t, &child.Leaf{Stable: "stable"}, recursive.Child.B.A.B.Leaf)
}

func TestOmitEveryScalar(t *testing.T) {
	m := &parent.Scalars{Double: 1, Float: 1, Int32: 1, Int64: 1, Uint32: 1, Uint64: 1, Sint32: 1, Sint64: 1, Fixed32: 1, Fixed64: 1, Sfixed32: 1, Sfixed64: 1, Bool: true, String_: "x", Bytes: []byte("x"), Enum: parent.Scalars_ONE}
	expected := proto.Clone(m)
	m.OmitDraftFields(func(string) bool { return true })
	require.True(t, proto.Equal(expected, m))
	m.OmitDraftFields(func(string) bool { return false })
	require.True(t, proto.Equal(&parent.Scalars{}, m))
}

func TestOmitDraftMessageReferences(t *testing.T) {
	for _, features := range [][]string{nil, {"feature-a"}, {"feature-b"}, {"feature-a", "feature-b"}} {
		t.Run(strings.Join(features, "+"), func(t *testing.T) {
			enabled := func(feature string) bool { return slices.Contains(features, feature) }
			value := func() *child.Draft { return &child.Draft{Value: "value", Extra: "extra"} }
			m := &parent.DraftReferences{
				Stable: "stable", Single: value(), List: []*child.Draft{nil, value()},
				ByName: map[string]*child.Draft{"nil": nil, "value": value()},
				Choice: &parent.DraftReferences_Draft{Draft: value()}, Gated: value(),
				Inner: &child.Draft_Inner{Value: "inner"}, State: child.Draft_ONE,
				States: []child.Draft_State{child.Draft_ONE}, StateByName: map[string]child.Draft_State{"value": child.Draft_ONE},
				Empty: &child.Draft_Empty{},
			}
			expected := &parent.DraftReferences{Stable: "stable"}
			if enabled("feature-a") {
				kept := &child.Draft{Value: "value"}
				if enabled("feature-b") {
					kept.Extra = "extra"
					expected.Gated = proto.Clone(kept).(*child.Draft)
					expected.Inner = &child.Draft_Inner{Value: "inner"}
				}
				expected.Single = proto.Clone(kept).(*child.Draft)
				expected.List = []*child.Draft{nil, proto.Clone(kept).(*child.Draft)}
				expected.ByName = map[string]*child.Draft{"nil": nil, "value": proto.Clone(kept).(*child.Draft)}
				expected.Choice = &parent.DraftReferences_Draft{Draft: proto.Clone(kept).(*child.Draft)}
				expected.State, expected.States = child.Draft_ONE, []child.Draft_State{child.Draft_ONE}
				expected.StateByName, expected.Empty = map[string]child.Draft_State{"value": child.Draft_ONE}, &child.Draft_Empty{}
			}
			m.OmitDraftFields(enabled)
			require.True(t, proto.Equal(expected, m), "expected %v, got %v", expected, m)
			m.Choice = &parent.DraftReferences_StableChoice{StableChoice: "stable"}
			m.OmitDraftFields(enabled)
			require.Equal(t, "stable", m.GetStableChoice())
			m.Choice = (*parent.DraftReferences_Draft)(nil)
			require.NotPanics(t, func() { m.OmitDraftFields(enabled) })
		})
	}
}

func TestOmitDirectDraftMessage(t *testing.T) {
	m := &child.Draft{Value: "value", Extra: "extra"}
	m.ProtoReflect().SetUnknown([]byte{0x98, 0x06, 0x01})
	m.OmitDraftFields(func(feature string) bool { return feature == "feature-a" })
	require.Equal(t, "value", m.Value)
	require.Empty(t, m.Extra)
	require.NotEmpty(t, m.ProtoReflect().GetUnknown())
	m.OmitDraftFields(func(string) bool { return false })
	require.True(t, proto.Equal(&child.Draft{}, m))
	inner := &child.Draft_Inner{Value: "inner"}
	inner.OmitDraftFields(func(feature string) bool { return feature == "feature-b" })
	require.Empty(t, inner.Value)
	var nilDraft *child.Draft
	require.NotPanics(t, func() { nilDraft.OmitDraftFields(func(string) bool { return false }) })
	empty := &child.Draft_Empty{}
	empty.ProtoReflect().SetUnknown([]byte{0x98, 0x06, 0x01})
	empty.OmitDraftFields(func(feature string) bool { return feature == "feature-a" })
	require.NotEmpty(t, empty.ProtoReflect().GetUnknown())
	empty.OmitDraftFields(func(string) bool { return false })
	require.Empty(t, empty.ProtoReflect().GetUnknown())
}

func TestOmitConjunctiveMessageGates(t *testing.T) {
	for _, missing := range []string{"", "feature-a", "feature-b", "feature-c"} {
		t.Run("missing="+missing, func(t *testing.T) {
			m := &parent.DraftReferences{GatedInner: &child.Draft_Inner{Value: "inner"}}
			m.OmitDraftFields(func(feature string) bool { return feature != missing })
			if missing == "" {
				require.Equal(t, "inner", m.GatedInner.Value)
			} else {
				require.Nil(t, m.GatedInner)
			}
		})
	}
}

func fixtureRequest() *pluginpb.CodeGeneratorRequest {
	var files []*descriptorpb.FileDescriptorProto
	seen := map[string]bool{}
	var visit func(protoreflect.FileDescriptor)
	visit = func(f protoreflect.FileDescriptor) {
		if seen[f.Path()] {
			return
		}
		seen[f.Path()] = true
		for i := 0; i < f.Imports().Len(); i++ {
			visit(f.Imports().Get(i))
		}
		files = append(files, protodesc.ToFileDescriptorProto(f))
	}
	visit(parent.File_parent_message_proto)
	return &pluginpb.CodeGeneratorRequest{ProtoFile: files, FileToGenerate: []string{"annotations/draft.proto", "child/message.proto", "parent/message.proto"}, Parameter: proto.String("paths=source_relative")}
}

func TestDraftGenerationModes(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		gen, err := (protogen.Options{}).New(fixtureRequest())
		require.NoError(t, err)
		require.NoError(t, generate(gen, enabled))
		response := gen.Response()
		require.Empty(t, response.GetError())
		count := 0
		var helpers, omissions strings.Builder
		for _, f := range response.File {
			if strings.HasSuffix(f.GetName(), ".draft.pb.go") {
				count++
				omissions.WriteString(f.GetContent())
			} else if strings.HasSuffix(f.GetName(), ".go-helpers.pb.go") {
				helpers.WriteString(f.GetContent())
			}
		}
		require.Contains(t, helpers.String(), "func (val *Root) Marshal()")
		require.NotContains(t, helpers.String(), "func (val *Root_Nested) Marshal()")
		require.NotContains(t, helpers.String(), "func Draft_StateFromString(")
		require.Contains(t, helpers.String(), "func LevelFromString(")
		if enabled {
			require.Equal(t, 2, count)
			require.Contains(t, omissions.String(), "func (m *Root_Nested) OmitDraftFields(")
		} else {
			require.Zero(t, count)
		}
		require.NotZero(t, response.GetSupportedFeatures()&uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL))
	}
	req := fixtureRequest()
	req.ProtoFile = req.ProtoFile[:1]
	req.FileToGenerate = []string{req.ProtoFile[0].GetName()}
	gen, err := (protogen.Options{}).New(req)
	require.NoError(t, err)
	require.NoError(t, generate(gen, false))
	require.ErrorContains(t, generateDraft(gen), "requires")
}

func TestDraftPlannerFailures(t *testing.T) {
	cases := []struct {
		name, want string
		mutate     func(*pluginpb.CodeGeneratorRequest)
		mutateGen  func(*protogen.Plugin)
	}{
		{name: "schema type", want: "malformed", mutate: func(r *pluginpb.CodeGeneratorRequest) {
			r.ProtoFile[1].Extension[0].Type = descriptorpb.FieldDescriptorProto_TYPE_BOOL.Enum()
		}},
		{name: "schema extendee", want: "malformed", mutate: func(r *pluginpb.CodeGeneratorRequest) {
			r.ProtoFile[1].Extension[0].Extendee = proto.String(".google.protobuf.FileOptions")
		}},
		{name: "dependency", want: "affected dependency", mutate: func(r *pluginpb.CodeGeneratorRequest) { r.FileToGenerate = []string{"parent/message.proto"} }},
		{name: "collision", want: "name collision", mutate: func(r *pluginpb.CodeGeneratorRequest) {
			r.ProtoFile[len(r.ProtoFile)-1].MessageType[0].Field[0].Name = proto.String("omit_draft_fields")
		}},
		{name: "opaque", want: "open Go structs", mutateGen: func(g *protogen.Plugin) {
			g.FilesByPath["parent/message.proto"].Messages[0].APILevel = gofeaturespb.GoFeatures_API_OPAQUE
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := fixtureRequest()
			if tc.mutate != nil {
				tc.mutate(req)
			}
			gen, err := (protogen.Options{}).New(req)
			require.NoError(t, err)
			if tc.mutateGen != nil {
				tc.mutateGen(gen)
			}
			_, err = draftPlan(gen)
			require.ErrorContains(t, err, tc.want)
		})
	}
	req := fixtureRequest()
	for _, file := range req.ProtoFile {
		for _, m := range file.MessageType {
			for _, f := range m.Field {
				if f.Options != nil {
					raw, err := proto.Marshal(f.Options)
					require.NoError(t, err)
					f.Options = &descriptorpb.FieldOptions{}
					f.Options.ProtoReflect().SetUnknown(raw)
				}
			}
		}
	}
	gen, err := (protogen.Options{}).New(req)
	require.NoError(t, err)
	plan, err := draftPlan(gen)
	require.NoError(t, err)
	require.Equal(t, "feature-a", plan.features["omission.child.Leaf.a"])
	req = fixtureRequest()
	f := req.ProtoFile[len(req.ProtoFile)-1].MessageType[0].Field[0]
	f.Options = &descriptorpb.FieldOptions{}
	f.Options.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 98008, protowire.VarintType), 1))
	gen, err = (protogen.Options{}).New(req)
	require.NoError(t, err)
	_, err = draftPlan(gen)
	require.ErrorContains(t, err, "malformed")
}

func TestDraftSharedClassification(t *testing.T) {
	corpus := "testdata/classification"
	entries, err := os.ReadDir(corpus)
	require.NoError(t, err)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		t.Run(entry.Name(), func(t *testing.T) {
			dir := filepath.Join(corpus, entry.Name())
			var expected struct {
				Error       string            `json:"error"`
				Annotations map[string]string `json:"annotations"`
			}
			raw, err := os.ReadFile(filepath.Join(dir, "expected.json"))
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &expected))
			var inputs []string
			require.NoError(t, filepath.WalkDir(filepath.Join(dir, "input"), func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !d.IsDir() && strings.HasSuffix(path, ".proto") {
					inputs = append(inputs, path)
				}
				return nil
			}))
			output := filepath.Join(t.TempDir(), "schema.pb")
			args := []string{"-I" + filepath.Join(dir, "input"), "--include_imports", "--descriptor_set_out=" + output}
			args = append(args, inputs...)
			out, err := exec.Command("protoc", args...).CombinedOutput()
			require.NoError(t, err, "%s", out)
			raw, err = os.ReadFile(output)
			require.NoError(t, err)
			var set descriptorpb.FileDescriptorSet
			require.NoError(t, proto.Unmarshal(raw, &set))
			req := &pluginpb.CodeGeneratorRequest{ProtoFile: set.File}
			for _, f := range set.File {
				if f.GetName() != "google/protobuf/descriptor.proto" {
					if f.Options == nil {
						f.Options = &descriptorpb.FileOptions{}
					}
					f.Options.GoPackage = proto.String("go.temporal.io/api/testclassification/" + strings.ReplaceAll(f.GetPackage(), ".", "/"))
					req.FileToGenerate = append(req.FileToGenerate, f.GetName())
				}
			}
			gen, err := (protogen.Options{}).New(req)
			require.NoError(t, err)
			plan, err := draftPlan(gen)
			if expected.Error != "" {
				require.ErrorContains(t, err, expected.Error)
				return
			}
			require.NoError(t, err)
			actual := map[string]string{}
			for _, features := range []map[protoreflect.FullName]string{
				plan.features,
				plan.messageFeatures,
				plan.methodFeatures,
			} {
				for name, feature := range features {
					actual[string(name)] = feature
				}
			}
			if expected.Annotations == nil {
				expected.Annotations = map[string]string{}
			}
			require.Equal(t, expected.Annotations, actual)
		})
	}
}

func TestDraftExcludedChannels(t *testing.T) {
	base := fixtureRequest()
	// Keep descriptor.proto and annotations/draft.proto from the fixture.
	schemaFiles := base.ProtoFile[:2]

	draftFieldOpts := func(feature string) *descriptorpb.FieldOptions {
		opts := &descriptorpb.FieldOptions{}
		opts.ProtoReflect().SetUnknown(protowire.AppendString(protowire.AppendTag(nil, 98008, protowire.BytesType), feature))
		return opts
	}
	draftMsgOpts := func(feature string) *descriptorpb.MessageOptions {
		opts := &descriptorpb.MessageOptions{}
		opts.ProtoReflect().SetUnknown(protowire.AppendString(protowire.AppendTag(nil, 98008, protowire.BytesType), feature))
		return opts
	}
	makeFile := func(path, pkg string, deps []string, msgs ...*descriptorpb.DescriptorProto) *descriptorpb.FileDescriptorProto {
		return &descriptorpb.FileDescriptorProto{
			Name:       proto.String(path),
			Package:    proto.String(pkg),
			Syntax:     proto.String("proto3"),
			Dependency: append([]string{"annotations/draft.proto"}, deps...),
			Options: &descriptorpb.FileOptions{
				GoPackage: proto.String("go.temporal.io/api/testexcluded/" + strings.ReplaceAll(pkg, ".", "/")),
			},
			MessageType: msgs,
		}
	}
	stringField := func(name string, num int32, draftFeature string) *descriptorpb.FieldDescriptorProto {
		f := &descriptorpb.FieldDescriptorProto{
			Name:     proto.String(name),
			Number:   proto.Int32(num),
			Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
			JsonName: proto.String(name),
		}
		if draftFeature != "" {
			f.Options = draftFieldOpts(draftFeature)
		}
		return f
	}
	msgField := func(name string, num int32, typeName string) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{
			Name:     proto.String(name),
			Number:   proto.Int32(num),
			Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
			TypeName: proto.String(typeName),
			JsonName: proto.String(name),
		}
	}
	runPlan := func(t *testing.T, extra ...*descriptorpb.FileDescriptorProto) (*omissionPlan, error) {
		t.Helper()
		req := &pluginpb.CodeGeneratorRequest{
			ProtoFile: append(slices.Clone(schemaFiles), extra...),
			Parameter: proto.String("paths=source_relative"),
		}
		for _, f := range extra {
			req.FileToGenerate = append(req.FileToGenerate, f.GetName())
		}
		gen, err := (protogen.Options{}).New(req)
		require.NoError(t, err)
		return draftPlan(gen)
	}

	directCases := []struct {
		name       string
		path, pkg  string
		msg        *descriptorpb.DescriptorProto
		wantMsg    string
		wantReason string
	}{
		{
			name: "direct draft field on nexus.v1",
			path: "nexus/v1/message.proto",
			pkg:  "temporal.api.nexus.v1",
			msg: &descriptorpb.DescriptorProto{
				Name:  proto.String("Request"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
			},
			wantMsg:    "temporal.api.nexus.v1.Request",
			wantReason: "direct Nexus HTTP handlers",
		},
		{
			name: "direct draft field on errordetails.v1",
			path: "errordetails/v1/message.proto",
			pkg:  "temporal.api.errordetails.v1",
			msg: &descriptorpb.DescriptorProto{
				Name:  proto.String("NotFoundFailure"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
			},
			wantMsg:    "temporal.api.errordetails.v1.NotFoundFailure",
			wantReason: "gRPC status details",
		},
		{
			name: "direct draft field on common.v1.Link",
			path: "common/v1/message.proto",
			pkg:  "temporal.api.common.v1",
			msg: &descriptorpb.DescriptorProto{
				Name:  proto.String("Link"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
			},
			wantMsg:    "temporal.api.common.v1.Link",
			wantReason: "HTTP Link headers",
		},
		{
			name: "direct draft field on common.v1.Payload",
			path: "common/v1/message.proto",
			pkg:  "temporal.api.common.v1",
			msg: &descriptorpb.DescriptorProto{
				Name:  proto.String("Payload"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
			},
			wantMsg:    "temporal.api.common.v1.Payload",
			wantReason: "PayloadSerializer",
		},
		{
			name: "direct draft field on failure.v1.Failure",
			path: "failure/v1/message.proto",
			pkg:  "temporal.api.failure.v1",
			msg: &descriptorpb.DescriptorProto{
				Name:  proto.String("Failure"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
			},
			wantMsg:    "temporal.api.failure.v1.Failure",
			wantReason: "protojson",
		},
		{
			name: "direct draft_message on nexus.v1",
			path: "nexus/v1/message.proto",
			pkg:  "temporal.api.nexus.v1",
			msg: &descriptorpb.DescriptorProto{
				Name:    proto.String("DraftEndpoint"),
				Options: draftMsgOpts("feat"),
				Field:   []*descriptorpb.FieldDescriptorProto{stringField("name", 1, "")},
			},
			wantMsg:    "temporal.api.nexus.v1.DraftEndpoint",
			wantReason: "direct Nexus HTTP handlers",
		},
	}

	for _, tc := range directCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runPlan(t, makeFile(tc.path, tc.pkg, nil, tc.msg))
			require.Error(t, err)
			require.ErrorContains(t, err, tc.wantMsg)
			require.ErrorContains(t, err, tc.wantReason)
		})
	}

	t.Run("transitive draft reachability from nexus.v1", func(t *testing.T) {
		helperFile := makeFile("other/v1/message.proto", "temporal.api.other.v1", nil, &descriptorpb.DescriptorProto{
			Name:  proto.String("Inner"),
			Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
		})
		nexusFile := makeFile("nexus/v1/message.proto", "temporal.api.nexus.v1", []string{"other/v1/message.proto"}, &descriptorpb.DescriptorProto{
			Name:  proto.String("StartOperationRequest"),
			Field: []*descriptorpb.FieldDescriptorProto{msgField("inner", 1, ".temporal.api.other.v1.Inner")},
		})
		_, err := runPlan(t, helperFile, nexusFile)
		require.Error(t, err)
		require.ErrorContains(t, err, "temporal.api.nexus.v1.StartOperationRequest")
		require.ErrorContains(t, err, "direct Nexus HTTP handlers")
	})

	t.Run("transitive draft reachability from common.v1.Link", func(t *testing.T) {
		helperFile := makeFile("other/v1/message.proto", "temporal.api.other.v1", nil, &descriptorpb.DescriptorProto{
			Name:  proto.String("Detail"),
			Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
		})
		commonFile := makeFile("common/v1/message.proto", "temporal.api.common.v1", []string{"other/v1/message.proto"}, &descriptorpb.DescriptorProto{
			Name:  proto.String("Link"),
			Field: []*descriptorpb.FieldDescriptorProto{msgField("detail", 1, ".temporal.api.other.v1.Detail")},
		})
		_, err := runPlan(t, helperFile, commonFile)
		require.Error(t, err)
		require.ErrorContains(t, err, "temporal.api.common.v1.Link")
		require.ErrorContains(t, err, "HTTP Link headers")
	})

	t.Run("non-excluded message referencing excluded message with own draft field succeeds", func(t *testing.T) {
		commonFile := makeFile("common/v1/message.proto", "temporal.api.common.v1", nil,
			&descriptorpb.DescriptorProto{
				Name:  proto.String("Link"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("url", 1, "")},
			},
			&descriptorpb.DescriptorProto{
				Name:  proto.String("Payload"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("data", 1, "")},
			},
		)
		nexusFile := makeFile("nexus/v1/message.proto", "temporal.api.nexus.v1", nil, &descriptorpb.DescriptorProto{
			Name:  proto.String("Endpoint"),
			Field: []*descriptorpb.FieldDescriptorProto{stringField("id", 1, "")},
		})
		serviceFile := makeFile("workflowservice/v1/message.proto", "temporal.api.workflowservice.v1",
			[]string{"common/v1/message.proto", "nexus/v1/message.proto"},
			&descriptorpb.DescriptorProto{
				Name: proto.String("StartRequest"),
				Field: []*descriptorpb.FieldDescriptorProto{
					msgField("link", 1, ".temporal.api.common.v1.Link"),
					msgField("payload", 2, ".temporal.api.common.v1.Payload"),
					msgField("endpoint", 3, ".temporal.api.nexus.v1.Endpoint"),
					stringField("draft_option", 4, "feat"),
				},
			},
		)
		plan, err := runPlan(t, commonFile, nexusFile, serviceFile)
		require.NoError(t, err)
		require.True(t, plan.affected["temporal.api.workflowservice.v1.StartRequest"])
		require.False(t, plan.affected["temporal.api.common.v1.Link"])
		require.False(t, plan.affected["temporal.api.common.v1.Payload"])
		require.False(t, plan.affected["temporal.api.nexus.v1.Endpoint"])
	})

	t.Run("nested message under excluded root is rejected while sibling prefix is allowed", func(t *testing.T) {
		nestedFile := makeFile("common/v1/message.proto", "temporal.api.common.v1", nil,
			&descriptorpb.DescriptorProto{
				Name:  proto.String("Link"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("url", 1, "")},
				NestedType: []*descriptorpb.DescriptorProto{
					{
						Name:  proto.String("UnreferencedNested"),
						Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
					},
				},
			},
		)
		_, err := runPlan(t, nestedFile)
		require.Error(t, err)
		require.ErrorContains(t, err, "temporal.api.common.v1.Link.UnreferencedNested")
		require.ErrorContains(t, err, "HTTP Link headers")

		siblingFile := makeFile("common/v1/message.proto", "temporal.api.common.v1", nil,
			&descriptorpb.DescriptorProto{
				Name:  proto.String("Link"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("url", 1, "")},
			},
			&descriptorpb.DescriptorProto{
				Name:  proto.String("LinkExtra"),
				Field: []*descriptorpb.FieldDescriptorProto{stringField("draft_field", 1, "feat")},
			},
		)
		plan, err := runPlan(t, siblingFile)
		require.NoError(t, err)
		require.True(t, plan.affected["temporal.api.common.v1.LinkExtra"])
		require.False(t, plan.affected["temporal.api.common.v1.Link"])
	})
}

func TestDraftMethodValidationAndGeneration(t *testing.T) {
	base := fixtureRequest()
	schemaFiles := base.ProtoFile[:2]

	draftMsgOpts := func(feature string) *descriptorpb.MessageOptions {
		opts := &descriptorpb.MessageOptions{}
		opts.ProtoReflect().SetUnknown(protowire.AppendString(protowire.AppendTag(nil, 98008, protowire.BytesType), feature))
		return opts
	}
	draftMethodOpts := func(feature string) *descriptorpb.MethodOptions {
		opts := &descriptorpb.MethodOptions{}
		opts.ProtoReflect().SetUnknown(protowire.AppendString(protowire.AppendTag(nil, 98008, protowire.BytesType), feature))
		return opts
	}
	stringField := func(name string, num int32) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{
			Name:     proto.String(name),
			Number:   proto.Int32(num),
			Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
			JsonName: proto.String(name),
		}
	}
	makePlugin := func(t *testing.T, extra ...*descriptorpb.FileDescriptorProto) *protogen.Plugin {
		t.Helper()
		req := &pluginpb.CodeGeneratorRequest{
			ProtoFile: append(slices.Clone(schemaFiles), extra...),
			Parameter: proto.String("paths=source_relative"),
		}
		for _, f := range extra {
			req.FileToGenerate = append(req.FileToGenerate, f.GetName())
		}
		gen, err := (protogen.Options{}).New(req)
		require.NoError(t, err)
		return gen
	}
	makeServiceFile := func(path, pkg, svcName string, msgs []*descriptorpb.DescriptorProto, methods []*descriptorpb.MethodDescriptorProto, deps ...string) *descriptorpb.FileDescriptorProto {
		return &descriptorpb.FileDescriptorProto{
			Name:       proto.String(path),
			Package:    proto.String(pkg),
			Syntax:     proto.String("proto3"),
			Dependency: append([]string{"annotations/draft.proto"}, deps...),
			Options: &descriptorpb.FileOptions{
				GoPackage: proto.String("go.temporal.io/api/testdraftmethod/" + strings.ReplaceAll(pkg, ".", "/")),
			},
			MessageType: msgs,
			Service: []*descriptorpb.ServiceDescriptorProto{
				{
					Name:   proto.String(svcName),
					Method: methods,
				},
			},
		}
	}

	t.Run("matching draft_message request and response generates OmitDraftFields on both", func(t *testing.T) {
		rrFile := &descriptorpb.FileDescriptorProto{
			Name:       proto.String("workflowservice/v1/request_response.proto"),
			Package:    proto.String("temporal.api.workflowservice.v1"),
			Syntax:     proto.String("proto3"),
			Dependency: []string{"annotations/draft.proto"},
			Options: &descriptorpb.FileOptions{
				GoPackage: proto.String("go.temporal.io/api/testdraftmethod/temporal/api/workflowservice/v1"),
			},
			MessageType: []*descriptorpb.DescriptorProto{
				{
					Name:    proto.String("DraftRequest"),
					Options: draftMsgOpts("feat-alpha"),
					Field:   []*descriptorpb.FieldDescriptorProto{stringField("name", 1)},
				},
				{
					Name:    proto.String("DraftResponse"),
					Options: draftMsgOpts("feat-alpha"),
					Field:   []*descriptorpb.FieldDescriptorProto{stringField("value", 1)},
				},
			},
		}
		svcFile := makeServiceFile(
			"workflowservice/v1/service.proto",
			"temporal.api.workflowservice.v1",
			"WorkflowService",
			nil,
			[]*descriptorpb.MethodDescriptorProto{
				{
					Name:       proto.String("DraftCall"),
					InputType:  proto.String(".temporal.api.workflowservice.v1.DraftRequest"),
					OutputType: proto.String(".temporal.api.workflowservice.v1.DraftResponse"),
					Options:    draftMethodOpts("feat-alpha"),
				},
			},
			"workflowservice/v1/request_response.proto",
		)
		gen := makePlugin(t, rrFile, svcFile)
		require.NoError(t, generate(gen, true))
		resp := gen.Response()
		require.Empty(t, resp.GetError())

		var draftFiles []string
		var draftContent strings.Builder
		for _, f := range resp.File {
			if strings.HasSuffix(f.GetName(), ".draft.pb.go") {
				draftFiles = append(draftFiles, f.GetName())
				draftContent.WriteString(f.GetContent())
			}
		}
		require.Equal(t, []string{"workflowservice/v1/request_response.draft.pb.go"}, draftFiles)
		require.Contains(t, draftContent.String(), "func (m *DraftRequest) OmitDraftFields(enabled func(string) bool)")
		require.Contains(t, draftContent.String(), "func (m *DraftResponse) OmitDraftFields(enabled func(string) bool)")
		require.Contains(t, draftContent.String(), `!enabled("feat-alpha")`)
	})

	t.Run("nested draft_message with mismatched enclosing parent feature fails", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			input  string
			output string
		}{
			{
				name:   "input nested draft_message",
				input:  ".temporal.api.workflowservice.v1.Outer.Inner",
				output: ".temporal.api.workflowservice.v1.Stable",
			},
			{
				name:   "output nested draft_message",
				input:  ".temporal.api.workflowservice.v1.Stable",
				output: ".temporal.api.workflowservice.v1.Outer.Inner",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				file := makeServiceFile(
					"workflowservice/v1/service.proto",
					"temporal.api.workflowservice.v1",
					"WorkflowService",
					[]*descriptorpb.DescriptorProto{
						{
							Name:    proto.String("Outer"),
							Options: draftMsgOpts("feature-a"),
							NestedType: []*descriptorpb.DescriptorProto{
								{
									Name:    proto.String("Inner"),
									Options: draftMsgOpts("feature-b"),
								},
							},
						},
						{Name: proto.String("Stable")},
					},
					[]*descriptorpb.MethodDescriptorProto{
						{
							Name:       proto.String("NestedCall"),
							InputType:  proto.String(tc.input),
							OutputType: proto.String(tc.output),
							Options:    draftMethodOpts("feature-b"),
						},
					},
				)
				_, err := draftPlan(makePlugin(t, file))
				require.ErrorContains(t, err, "does not match")
			})
		}
	})

	t.Run("streaming draft_method fails for client and server streaming", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			clientStreaming bool
			serverStreaming bool
		}{
			{name: "client streaming", clientStreaming: true},
			{name: "server streaming", serverStreaming: true},
			{name: "bidi streaming", clientStreaming: true, serverStreaming: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				file := makeServiceFile(
					"workflowservice/v1/service.proto",
					"temporal.api.workflowservice.v1",
					"WorkflowService",
					[]*descriptorpb.DescriptorProto{{Name: proto.String("Msg")}},
					[]*descriptorpb.MethodDescriptorProto{
						{
							Name:            proto.String("StreamCall"),
							InputType:       proto.String(".temporal.api.workflowservice.v1.Msg"),
							OutputType:      proto.String(".temporal.api.workflowservice.v1.Msg"),
							ClientStreaming: proto.Bool(tc.clientStreaming),
							ServerStreaming: proto.Bool(tc.serverStreaming),
							Options:         draftMethodOpts("feat"),
						},
					},
				)
				_, err := draftPlan(makePlugin(t, file))
				require.ErrorContains(t, err, "draft_method is not supported on streaming RPC")
			})
		}
	})

	t.Run("service coverage allows WorkflowService, OperatorService, and non-temporal.api services while rejecting uncovered temporal.api services", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			path    string
			pkg     string
			svcName string
			wantErr string
		}{
			{
				name:    "WorkflowService allowed",
				path:    "workflowservice/v1/service.proto",
				pkg:     "temporal.api.workflowservice.v1",
				svcName: "WorkflowService",
			},
			{
				name:    "OperatorService allowed",
				path:    "operatorservice/v1/service.proto",
				pkg:     "temporal.api.operatorservice.v1",
				svcName: "OperatorService",
			},
			{
				name:    "synthetic non-temporal.api service allowed",
				path:    "custom/v1/service.proto",
				pkg:     "custom.v1",
				svcName: "CustomService",
			},
			{
				name:    "uncovered temporal.api service rejected",
				path:    "export/v1/service.proto",
				pkg:     "temporal.api.export.v1",
				svcName: "ExportService",
				wantErr: "draft_method is not supported on service",
			},
			{
				name:    "uncovered service in workflowservice package rejected",
				path:    "workflowservice/v1/other.proto",
				pkg:     "temporal.api.workflowservice.v1",
				svcName: "OtherService",
				wantErr: "draft_method is not supported on service",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				file := makeServiceFile(
					tc.path,
					tc.pkg,
					tc.svcName,
					[]*descriptorpb.DescriptorProto{{Name: proto.String("Msg")}},
					[]*descriptorpb.MethodDescriptorProto{
						{
							Name:       proto.String("Call"),
							InputType:  proto.String("." + tc.pkg + ".Msg"),
							OutputType: proto.String("." + tc.pkg + ".Msg"),
							Options:    draftMethodOpts("feat"),
						},
					},
				)
				plan, err := draftPlan(makePlugin(t, file))
				if tc.wantErr != "" {
					require.ErrorContains(t, err, tc.wantErr)
					return
				}
				require.NoError(t, err)
				require.Equal(t, "feat", plan.methodFeatures[protoreflect.FullName(tc.pkg+"."+tc.svcName+".Call")])
			})
		}
	})

	t.Run("invalid feature values on draft_method fail", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			feature string
		}{
			{name: "empty", feature: ""},
			{name: "spaces only", feature: "   "},
			{name: "internal space", feature: "feature a"},
			{name: "trailing whitespace", feature: "feature-a "},
			{name: "tab", feature: "feature\ta"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				file := makeServiceFile(
					"workflowservice/v1/service.proto",
					"temporal.api.workflowservice.v1",
					"WorkflowService",
					[]*descriptorpb.DescriptorProto{{Name: proto.String("Msg")}},
					[]*descriptorpb.MethodDescriptorProto{
						{
							Name:       proto.String("Call"),
							InputType:  proto.String(".temporal.api.workflowservice.v1.Msg"),
							OutputType: proto.String(".temporal.api.workflowservice.v1.Msg"),
							Options:    draftMethodOpts(tc.feature),
						},
					},
				)
				_, err := draftPlan(makePlugin(t, file))
				require.ErrorContains(t, err, "draft feature must be nonempty and contain no whitespace")
			})
		}
	})
}
