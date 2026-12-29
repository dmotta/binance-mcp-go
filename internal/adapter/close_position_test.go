package adapter

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/adshao/go-binance/v2/futures"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// closeWith runs ClosePosition against the given positions and returns the
// orders sent. The order for the leg named failLeg is rejected.
func closeWith(t *testing.T, positions, failLeg string) (orders []url.Values, closed int, err error) {
	t.Helper()
	fut := futures.NewClient("test-key", "test-secret")
	fut.HTTPClient = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, positions
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			v, _ := url.ParseQuery(string(raw) + "&" + r.URL.RawQuery)
			orders = append(orders, v)
			body = `{"symbol":"BTCUSDT","orderId":1,"status":"FILLED"}`
			if failLeg != "" && v.Get("positionSide") == failLeg {
				status, body = http.StatusBadRequest, `{"code":-2019,"msg":"Margin is insufficient."}`
			}
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	res, err := New(nil, fut, nil, "testnet").ClosePosition(context.Background(), "BTCUSDT")
	return orders, len(res), err
}

const hedgePositions = `[
	{"symbol":"BTCUSDT","positionAmt":"1","positionSide":"LONG"},
	{"symbol":"BTCUSDT","positionAmt":"-2","positionSide":"SHORT"}]`

// close_position promises to close the entire position; in hedge mode that is
// both legs.
func TestClosePosition_HedgeModeClosesBothLegs(t *testing.T) {
	orders, closed, err := closeWith(t, hedgePositions, "")
	if err != nil || closed != 2 || len(orders) != 2 {
		t.Fatalf("closed=%d orders=%v err=%v; want both legs closed", closed, orders, err)
	}
	for i, want := range []string{"LONG SELL 1", "SHORT BUY 2"} {
		o := orders[i]
		if got := o.Get("positionSide") + " " + o.Get("side") + " " + o.Get("quantity"); got != want {
			t.Errorf("order %d = %q, want %q", i, got, want)
		}
	}
}

func TestClosePosition_OneLegFailingDoesNotHideTheOther(t *testing.T) {
	orders, closed, err := closeWith(t, hedgePositions, "LONG")
	if len(orders) != 2 || closed != 1 {
		t.Fatalf("sent %d orders, closed %d; the SHORT leg must still be closed", len(orders), closed)
	}
	if err == nil || !strings.Contains(err.Error(), "LONG leg of 1 NOT closed") {
		t.Errorf("error does not say which leg is still open: %v", err)
	}
}

func TestClosePosition_OneWayModeIsReduceOnly(t *testing.T) {
	orders, closed, err := closeWith(t, `[{"symbol":"BTCUSDT","positionAmt":"-0.004","positionSide":"BOTH"}]`, "")
	if err != nil || closed != 1 || len(orders) != 1 {
		t.Fatalf("closed=%d orders=%v err=%v", closed, orders, err)
	}
	if o := orders[0]; o.Get("side") != "BUY" || o.Get("quantity") != "0.004" || o.Get("reduceOnly") != "true" {
		t.Errorf("unexpected closing order: %v", o)
	}
}

func TestClosePosition_NothingOpen(t *testing.T) {
	orders, _, err := closeWith(t, `[{"symbol":"BTCUSDT","positionAmt":"0.000","positionSide":"BOTH"}]`, "")
	if err == nil || len(orders) != 0 {
		t.Errorf("want an error and no orders, got err=%v orders=%v", err, orders)
	}
}
