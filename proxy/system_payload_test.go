package proxy

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	common "go.temporal.io/api/common/v1"
	nexus "go.temporal.io/api/nexus/v1"
	workflowservice "go.temporal.io/api/workflowservice/v1"
)

// A worker command received in a Nexus poll response bypasses the payload codec.
func TestWorkerCommandSystemPayload(t *testing.T) {
	// Use the wire type name and an empty protobuf message so the test does not
	// import the worker-service package and register the type itself.
	response := &workflowservice.PollNexusTaskQueueResponse{
		Request: &nexus.Request{Variant: &nexus.Request_StartOperation{
			StartOperation: &nexus.StartOperationRequest{Payload: &common.Payload{
				Metadata: map[string][]byte{
					SystemPayloadMetadataKey: []byte(systemPayloadMarkerValue),
					"encoding":               []byte(binaryProtobufEncoding),
					"messageType":            []byte("temporal.api.nexusservices.workerservice.v1.ExecuteCommandsRequest"),
				},
			}},
		}},
	}

	err := VisitPayloads(context.Background(), response, VisitPayloadsOptions{
		Visitor: func(_ *VisitPayloadsContext, payloads []*common.Payload) ([]*common.Payload, error) {
			t.Error("worker command envelope was passed to the payload visitor")
			return payloads, nil
		},
	})
	require.NoError(t, err)
}
