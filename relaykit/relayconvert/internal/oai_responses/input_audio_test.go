package oairesponses

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInputAudioFormatConsistentAcrossOpenAIProtocols(t *testing.T) {
	for _, tc := range []struct{ format, want string }{
		{"audio/mpeg", "audio/mpeg"}, {" MP3 ", "audio/mp3"}, {" Audio/WAV ", "audio/wav"}, {"", ""},
	} {
		t.Run(tc.format, func(t *testing.T) {
			payload := map[string]any{"format": tc.format, "data": "AAAA"}
			chat := dto.MediaContent{Type: dto.ContentTypeInputAudio, InputAudio: payload}
			results := []types.FileSource{chat.ToFileSource(), ContentPartToFileSource(map[string]any{"type": "input_audio", "input_audio": payload})}
			for _, result := range results {
				audio, ok := result.(*types.Base64Source)
				require.True(t, ok)
				assert.Equal(t, tc.want, audio.MimeType)
				assert.Equal(t, "AAAA", audio.GetRawData())
			}
		})
	}
}
