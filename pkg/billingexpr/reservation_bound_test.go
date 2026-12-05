package billingexpr

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestReservationUpperBound(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want float64
	}{
		{"p+c*2", 240},
		{"c < 15 ? c*10 : c", 200},
		{"tier('priced',p+c+cc*2+cc1h*3+cc12h*4)", 1320},
		{"(param('expedite') == 'yes' ? 2 : 1)*c", 40},
		{"tier('request', fixed(0.001))", 1000},
		{"v1:max(p,c)", 200},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			got, err := ReservationUpperBound(tc.expr, 100, 20)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}
func TestReservationUnsupported(t *testing.T) {
	for _, e := range []string{"-p+c", "c/0", "p/c", "param('price')*c", "c%2", "c*1e200*1e200"} {
		t.Run(e, func(t *testing.T) { _, err := ReservationUpperBound(e, 100, 20); require.Error(t, err) })
	}
}
