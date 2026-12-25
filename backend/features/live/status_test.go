package live

import (
	"errors"
	"testing"
)

func TestStatusOf(t *testing.T) {
	for _, one := range []struct {
		err  error
		want uint16
	}{
		{Log.Code("not_for_guests").Errorf("no"), 403},
		{Log.Wrapf(Log.Code("access_denied").Errorf("no"), "the query failed"), 403},
		{Log.Code("scan_limit").Errorf("too much"), 500},
		{errors.New("broken"), 500},
	} {
		if got := StatusOf(one.err); got != one.want {
			t.Errorf("%v: %d, want %d", one.err, got, one.want)
		}
	}
}
