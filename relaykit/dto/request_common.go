package dto

import (
	"github.com/QuantumNous/new-api/relaykit/types"
	"net/http"
)

type Request interface {
	GetTokenCountMeta() *types.TokenCountMeta
	IsStream(c *http.Request) bool
	SetModelName(modelName string)
}

// PayloadFreeRequest is a request that can leave its bulk behind once the
// upstream body has been built from it. WithoutPayload returns a copy that
// keeps every setting and drops what a client sends by the megabyte:
// messages, inputs, prompts and tool definitions. The copy answers the
// questions asked while a response is relayed (type, stream, n, limits); it
// is not a request to send.
type PayloadFreeRequest interface {
	Request
	WithoutPayload() Request
}

type BaseRequest struct {
}

func (b *BaseRequest) GetTokenCountMeta() *types.TokenCountMeta {
	return &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
}
func (b *BaseRequest) IsStream(c *http.Request) bool {
	return false
}
func (b *BaseRequest) SetModelName(modelName string) {}
