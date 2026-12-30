package main

import "testing"

func TestProbeRejectsFailedTerminalEnvelopes(t *testing.T) {
	for _, event := range []string{
		`{"error":{"message":"failed"}}`,
		`{"type":"response.failed","response":{"status":"failed"}}`,
		`{"type":"response.incomplete","response":{"status":"incomplete"}}`,
	} {
		if _, _, err := decodeProbeEvent([]byte(event)); err == nil {
			t.Fatalf("failed terminal accepted: %s", event)
		}
	}
}
