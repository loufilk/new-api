package common

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCachedNativeBodyStorageRejectsNilAndNonnativeWithoutMethods(t *testing.T) {
	storage, ok := CachedNativeBodyStorage(nil)
	require.False(t, ok)
	require.Nil(t, storage)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	storage, ok = CachedNativeBodyStorage(c)
	require.False(t, ok)
	require.Nil(t, storage)
	for _, v := range []any{nil, (*memoryStorage)(nil), (*diskStorage)(nil), &nativeStorageRejectFixture{}, nativeStorageRejectFixture{}} {
		c.Set(KeyBodyStorage, v)
		storage, ok = CachedNativeBodyStorage(c)
		require.False(t, ok)
		require.Nil(t, storage)
	}
}

// A wrapper whose methods will panic if mistakenly invoked via its nil
// embedded interface. Cases above include pointer and noncomparable value.
type nativeStorageRejectFixture struct {
	BodyStorage
	data []byte
}
