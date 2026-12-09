package proxy

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	common "go.temporal.io/api/common/v1"
	nexus "go.temporal.io/api/nexus/v1"
	workflowservice "go.temporal.io/api/workflowservice/v1"
)

// The proxy can decode a worker command marked as a system payload in a Nexus
// poll response without passing the envelope to the application codec.
func TestVisitPayloadsDecodesWorkerCommandEnvelopeWithoutCallingVisitor(t *testing.T) {
	// An empty protobuf body and the wire type name let the test exercise the
	// lookup without importing the worker-service package. Importing it here
	// would register ExecuteCommandsRequest and mask a missing proxy import.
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
