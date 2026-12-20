package common

import (
	"io"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// The encoder copies MarshalJSON output into its own result, so these types
// would allocate each upstream body twice although their methods already return
// this codec's alias output. Errors and nil pointers fall back to common.Marshal.
func MarshalOutboundRequest(value any) ([]byte, error) {
	var request interface {
		MarshalJSON() ([]byte, error)
	}
	switch requestValue := value.(type) {
	case dto.GeneralOpenAIRequest:
		request = requestValue
	case *dto.GeneralOpenAIRequest:
		if requestValue != nil {
			request = requestValue
		}
	case dto.OpenAIResponsesRequest:
		request = requestValue
	case *dto.OpenAIResponsesRequest:
		if requestValue != nil {
			request = requestValue
		}
	}
	if request != nil {
		if data, err := request.MarshalJSON(); err == nil {
			return data, nil
		}
	}
	return common.Marshal(value)
}

// NewOutboundJSONBody wraps the already-marshaled upstream request body into a
// BodyStorage. When disk cache is enabled and the payload exceeds the configured
// threshold, the data is written to a temp file and the original []byte can be
// GC'd, significantly reducing the heap residency while waiting for the
// upstream provider to respond (the dominant cost for large base64 payloads).
//
// In memory mode the underlying memoryStorage reuses the same backing array,
// so this is equivalent to bytes.NewReader(data) in terms of memory usage.
//
// The caller MUST invoke closer.Close() once the upstream call has finished
// (typically via defer) to release the disk file / memory accounting. The
// channel dispatch releases the payload earlier, as soon as the upstream has
// answered a fully sent body, so a long response does not keep it alive.
//
// The returned body reads through its own cursor and exposes its size and
// replay capability. Request construction uses that metadata to populate
// ContentLength and GetBody. Closing the body, as the transport does, releases
// only its cursor; the caller retains ownership of the underlying storage
// through the separately returned closer.
func NewOutboundJSONBody(data []byte) (body common.ReplayableBody, closer io.Closer, err error) {
	storage, err := common.CreateBodyStorage(data)
	if err != nil {
		return nil, nil, err
	}
	return common.NewOwnedReplayableBodyReader(storage), storage, nil
}
