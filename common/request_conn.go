package common

import (
	"context"
	"net"
)

type requestConnContextKey struct{}

// ConnContext keeps the accepted connection available to request middleware.
func ConnContext(ctx context.Context, conn net.Conn) context.Context {
	return context.WithValue(ctx, requestConnContextKey{}, conn)
}

func requestConn(ctx context.Context) (net.Conn, bool) {
	conn, ok := ctx.Value(requestConnContextKey{}).(net.Conn)
	return conn, ok
}
