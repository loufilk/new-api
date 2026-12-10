package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

func TestOpenAIRequestPassthroughAdapters(t *testing.T) {
	for _, tc := range []struct {
		name    string
		apiType int
	}{
		{"jimeng", constant.APITypeJimeng},
		{"minimax", constant.APITypeMiniMax},
		{"newapi", constant.APITypeNewAPI},
		{"palm", constant.APITypePaLM},
		{"submodel", constant.APITypeSubmodel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adaptor := GetAdaptor(tc.apiType)
			if adaptor == nil {
				t.Fatal("missing adaptor")
			}
			request := &dto.GeneralOpenAIRequest{}
			got, err := adaptor.ConvertOpenAIRequest(nil, nil, request)
			if out, ok := got.(*dto.GeneralOpenAIRequest); err != nil || !ok || out != request {
				t.Fatalf("passthrough result = %T %v, error = %v; want original request pointer", got, got, err)
			}
			got, err = adaptor.ConvertOpenAIRequest(nil, nil, nil)
			if got != nil || err == nil || err.Error() != "request is nil" {
				t.Fatalf("nil request result = %v, error = %v; want nil, request is nil", got, err)
			}
		})
	}
}
