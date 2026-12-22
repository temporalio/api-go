//go:build !temporal_draft_unstable

package proxy

import (
	"os"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	_ "go.temporal.io/api/activity/v1"
	_ "go.temporal.io/api/batch/v1"
	_ "go.temporal.io/api/callback/v1"
	_ "go.temporal.io/api/command/v1"
	_ "go.temporal.io/api/common/v1"
	_ "go.temporal.io/api/compute/v1"
	_ "go.temporal.io/api/deployment/v1"
	_ "go.temporal.io/api/enums/v1"
	_ "go.temporal.io/api/errordetails/v1"
	_ "go.temporal.io/api/export/v1"
	_ "go.temporal.io/api/failure/v1"
	_ "go.temporal.io/api/filter/v1"
	_ "go.temporal.io/api/history/v1"
	_ "go.temporal.io/api/namespace/v1"
	_ "go.temporal.io/api/nexus/v1"
	_ "go.temporal.io/api/nexusoperation/v1"
	_ "go.temporal.io/api/nexusservices/workerservice/v1"
	_ "go.temporal.io/api/notificationservice/v1"
	_ "go.temporal.io/api/operatorservice/v1"
	_ "go.temporal.io/api/protocol/v1"
	_ "go.temporal.io/api/protometa/v1"
	_ "go.temporal.io/api/query/v1"
	_ "go.temporal.io/api/replication/v1"
	_ "go.temporal.io/api/rules/v1"
	_ "go.temporal.io/api/schedule/v1"
	_ "go.temporal.io/api/sdk/v1"
	_ "go.temporal.io/api/session/v1"
	_ "go.temporal.io/api/stream/v1"
	_ "go.temporal.io/api/streamservice/v1"
	_ "go.temporal.io/api/taskqueue/v1"
	_ "go.temporal.io/api/update/v1"
	_ "go.temporal.io/api/version/v1"
	_ "go.temporal.io/api/worker/v1"
	_ "go.temporal.io/api/workflow/v1"
	_ "go.temporal.io/api/workflowservice/v1"
)

const (
	draftOptionPrefix = "temporal.api.protometa.v1.draft"
	draftOptionTag    = protowire.Number(98008)
)

func TestUntaggedDraftIsolation(t *testing.T) {
	raw, err := os.ReadFile("../descriptor_set.pb")
	if err != nil {
		t.Fatalf("read ../descriptor_set.pb (run make gen-proto-desc): %v", err)
	}
	var fdSet descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(raw, &fdSet); err != nil {
		t.Fatalf("unmarshal ../descriptor_set.pb: %v", err)
	}

	expectedFiles := make(map[string]struct{})
	for _, f := range fdSet.File {
		name := f.GetName()
		if strings.HasPrefix(name, "temporal/api_next/") {
			t.Errorf("stable descriptor_set.pb unexpectedly contains api_next file %q", name)
		}
		if strings.HasPrefix(name, "temporal/api/") {
			if _, exists := expectedFiles[name]; exists {
				t.Errorf("duplicate temporal/api/ file %q in ../descriptor_set.pb", name)
			}
			expectedFiles[name] = struct{}{}
		}
	}
	if len(expectedFiles) == 0 {
		t.Fatal("descriptor_set.pb contained no temporal/api/ files")
	}

	registeredFiles := make(map[string]struct{})
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		assertNoDraftOptions(t, fd)
		p := fd.Path()
		if strings.HasPrefix(p, "temporal/api_next/") {
			t.Errorf("untagged build registered draft file path %q in GlobalFiles", p)
		}
		if strings.HasPrefix(p, "temporal/api/") {
			if p == "temporal/api/protometa/v1/draft.proto" {
				t.Errorf("untagged build unexpectedly registered %q", p)
			}
			registeredFiles[p] = struct{}{}
		}
		return true
	})

	// 1. 1:1 parity between ../descriptor_set.pb and protoregistry.GlobalFiles.
	var missing, extra []string
	for p := range expectedFiles {
		if _, ok := registeredFiles[p]; !ok {
			missing = append(missing, p)
		}
	}
	for p := range registeredFiles {
		if _, ok := expectedFiles[p]; !ok {
			extra = append(extra, p)
		}
	}
	slices.Sort(missing)
	slices.Sort(extra)
	if len(missing) > 0 {
		t.Errorf("temporal/api/ files in ../descriptor_set.pb missing from protoregistry.GlobalFiles (update blank imports in draft_isolation_test.go): %v", missing)
	}
	if len(extra) > 0 {
		t.Errorf("unexpected temporal/api* files registered in protoregistry.GlobalFiles not in ../descriptor_set.pb: %v", extra)
	}

	// 2. Zero temporal.api.protometa.v1 draft extensions or draft options anywhere.
	protoregistry.GlobalTypes.RangeExtensions(func(xt protoreflect.ExtensionType) bool {
		fullName := string(xt.TypeDescriptor().FullName())
		if strings.HasPrefix(fullName, draftOptionPrefix) {
			t.Errorf("untagged build registered draft extension %q in GlobalTypes", fullName)
		}
		return true
	})

	// 3. Zero messages implementing OmitDraftFields.
	type draftOmitter interface {
		OmitDraftFields(func(string) bool)
	}
	checkedMessages := 0
	protoregistry.GlobalTypes.RangeMessages(func(mt protoreflect.MessageType) bool {
		fullName := string(mt.Descriptor().FullName())
		if strings.HasPrefix(fullName, "temporal.api.") {
			checkedMessages++
		}
		if _, ok := mt.Zero().Interface().(draftOmitter); ok {
			t.Errorf("untagged message %q unexpectedly implements OmitDraftFields", fullName)
		}
		return true
	})
	if checkedMessages == 0 {
		t.Fatal("no temporal.api.* messages found in protoregistry.GlobalTypes")
	}
}

func assertNoDraftOptions(t *testing.T, d protoreflect.Descriptor) {
	t.Helper()
	if opts := d.Options(); opts != nil {
		msg := opts.ProtoReflect()
		msg.Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
			if fd.IsExtension() && strings.HasPrefix(string(fd.FullName()), draftOptionPrefix) {
				t.Errorf("descriptor %q carries draft option extension %q", d.FullName(), fd.FullName())
			}
			return true
		})
		raw := msg.GetUnknown()
		for len(raw) > 0 {
			num, typ, n := protowire.ConsumeTag(raw)
			if n < 0 {
				t.Errorf("descriptor %q has malformed unknown option wire bytes: %v", d.FullName(), protowire.ParseError(n))
				break
			}
			raw = raw[n:]
			if num == draftOptionTag {
				t.Errorf("descriptor %q carries unknown draft option tag %d", d.FullName(), num)
			}
			m := protowire.ConsumeFieldValue(num, typ, raw)
			if m < 0 {
				t.Errorf("descriptor %q has malformed unknown option value for tag %d: %v", d.FullName(), num, protowire.ParseError(m))
				break
			}
			raw = raw[m:]
		}
	}

	switch desc := d.(type) {
	case protoreflect.FileDescriptor:
		for i := range desc.Messages().Len() {
			assertNoDraftOptions(t, desc.Messages().Get(i))
		}
		for i := range desc.Enums().Len() {
			assertNoDraftOptions(t, desc.Enums().Get(i))
		}
		for i := range desc.Services().Len() {
			assertNoDraftOptions(t, desc.Services().Get(i))
		}
		for i := range desc.Extensions().Len() {
			assertNoDraftOptions(t, desc.Extensions().Get(i))
		}
	case protoreflect.MessageDescriptor:
		for i := range desc.Fields().Len() {
			assertNoDraftOptions(t, desc.Fields().Get(i))
		}
		for i := range desc.Oneofs().Len() {
			assertNoDraftOptions(t, desc.Oneofs().Get(i))
		}
		for i := range desc.Messages().Len() {
			assertNoDraftOptions(t, desc.Messages().Get(i))
		}
		for i := range desc.Enums().Len() {
			assertNoDraftOptions(t, desc.Enums().Get(i))
		}
		for i := range desc.Extensions().Len() {
			assertNoDraftOptions(t, desc.Extensions().Get(i))
		}
	case protoreflect.EnumDescriptor:
		for i := range desc.Values().Len() {
			assertNoDraftOptions(t, desc.Values().Get(i))
		}
	case protoreflect.ServiceDescriptor:
		for i := range desc.Methods().Len() {
			assertNoDraftOptions(t, desc.Methods().Get(i))
		}
	}
}
