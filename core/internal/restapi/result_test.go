package restapi

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestDecodeValidatesBeforeProjecting(t *testing.T) {
	cfg := baseConfig()
	cfg.Operations[0].ResponseSchema = json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"},"hidden":{"type":"boolean"}},"required":["id","hidden"]}`)
	cfg.Operations[0].ResponseFields = []string{"id"}
	op := compile(t, "https://example.com", cfg).Operations["lookup"]
	invalid := op.decodeResponse(200, []byte(`{"id":1,"hidden":"private"}`))
	if invalid.toolError == "" || invalid.value != nil {
		t.Fatal("invalid hidden field must reject the full response")
	}
	got := op.decodeResponse(200, []byte(`{"id":9007199254740993,"hidden":true}`))
	if got.toolError != "" || !reflect.DeepEqual(got.value, map[string]any{"id": json.Number("9007199254740993")}) {
		t.Fatalf("unexpected projected result: %+v", got)
	}
}

func TestObservationCompletion(t *testing.T) {
	unavailable := errors.New("audit unavailable")
	transport := errors.New("request failed")
	for _, tt := range []struct {
		name     string
		observed responseObservation
		result   operationResult
		err      error
		want     string
	}{
		{"projected success", responseObservation{status: 200, body: json.RawMessage(`{"hidden":true}`)}, operationResult{value: "projected"}, nil, `{"body":{"hidden":true},"statusCode":200}`},
		{"text error", responseObservation{status: 500, text: true, body: json.RawMessage("42")}, failure("HTTP failure"), nil, `{"body":"42","statusCode":500}`},
		{"token failure", responseObservation{}, failure("unavailable"), nil, `{"content":[{"text":"unavailable","type":"text"}],"isError":true}`},
		{"transport failure", responseObservation{}, operationResult{}, transport, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, completionErr := range []error{nil, unavailable} {
				calls := 0
				got, err := tt.observed.finish(func(raw json.RawMessage, err error) error {
					calls++
					if string(raw) != tt.want || err != tt.err {
						t.Fatalf("unexpected observation %s %v", raw, err)
					}
					return completionErr
				}, tt.result, tt.err)
				want, wantErr := tt.result, tt.err
				if completionErr != nil {
					want, wantErr = operationResult{}, completionErr
				}
				if calls != 1 || !reflect.DeepEqual(got, want) || err != wantErr {
					t.Fatalf("calls=%d result=%+v error=%v", calls, got, err)
				}
			}
		})
	}
}
