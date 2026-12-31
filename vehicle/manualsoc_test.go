package vehicle

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/loadpoint"
	corevehicle "github.com/evcc-io/evcc/core/vehicle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// manualSocVehicle is a test vehicle with configurable Soc and optional interfaces
type manualSocVehicle struct {
	*embed

	mu    sync.Mutex
	soc   float64
	err   error
	calls int
	block chan struct{}
}

func (v *manualSocVehicle) Soc() (float64, error) {
	v.mu.Lock()
	v.calls++
	block, soc, err := v.block, v.soc, v.err
	v.mu.Unlock()

	// block outside the mutex so tests can observe the call
	if block != nil {
		<-block
	}
	return soc, err
}

func (v *manualSocVehicle) setSoc(soc float64, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.soc, v.err = soc, err
}

func (v *manualSocVehicle) callCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.calls
}

func (v *manualSocVehicle) Status() (api.ChargeStatus, error) {
	return api.StatusB, nil
}

func (v *manualSocVehicle) Climater() (bool, error) {
	return true, nil
}

func (v *manualSocVehicle) WakeUp() error {
	return nil
}

func (v *manualSocVehicle) Range() (int64, error) {
	return 100, nil
}

func newManualSocVehicle(soc float64) *manualSocVehicle {
	return &manualSocVehicle{embed: &embed{}, soc: soc}
}

func TestManualSocFrozen(t *testing.T) {
	v := newManualSocVehicle(40)
	w := NewManualSoc(v).(*ManualSoc)

	w.SetManualSoc(66)

	soc, err := w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 66.0, soc)

	// still frozen within 0.01 of the baseline
	v.setSoc(40.005, nil)
	soc, err = w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 66.0, soc)
}

func TestManualSocUnderlyingError(t *testing.T) {
	v := newManualSocVehicle(40)
	w := NewManualSoc(v).(*ManualSoc)

	w.SetManualSoc(66)
	v.setSoc(40, errors.New("api error"))

	soc, err := w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 66.0, soc)
}

func TestManualSocRecovery(t *testing.T) {
	v := newManualSocVehicle(40)
	w := NewManualSoc(v).(*ManualSoc)

	w.SetManualSoc(66)

	v.setSoc(41, nil)
	soc, err := w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 41.0, soc)

	// override cleared: no fallback to the manual value
	soc, err = w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 41.0, soc)
}

func TestManualSocRecoveryAfterInvalidBaseline(t *testing.T) {
	v := newManualSocVehicle(40)
	w := NewManualSoc(v).(*ManualSoc)

	v.setSoc(40, errors.New("api error"))
	w.SetManualSoc(66)

	// baseline invalid: any successful read recovers, even the baseline value
	v.setSoc(40, nil)
	soc, err := w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 40.0, soc)
}

func TestManualSocSetReadsUnderlying(t *testing.T) {
	v := newManualSocVehicle(40)
	w := NewManualSoc(v).(*ManualSoc)

	require.Zero(t, v.callCount())

	w.SetManualSoc(66)

	// the override snapshots the underlying Soc with a plain read
	assert.Equal(t, 1, v.callCount())
}

func TestManualSocClear(t *testing.T) {
	v := newManualSocVehicle(40)
	w := NewManualSoc(v).(*ManualSoc)

	w.SetManualSoc(66)
	w.ClearManualSoc()

	soc, err := w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 40.0, soc)

	// a hanging underlying call must not hold the mutex, so Clear stays responsive
	w.SetManualSoc(66)
	v.mu.Lock()
	v.block = make(chan struct{})
	v.mu.Unlock()

	callsBefore := v.callCount()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = w.Soc()
	}()

	require.Eventually(t, func() bool {
		return v.callCount() == callsBefore+1
	}, time.Second, 10*time.Millisecond)

	cleared := make(chan struct{})
	go func() {
		defer close(cleared)
		w.ClearManualSoc()
	}()

	select {
	case <-cleared:
	case <-time.After(2 * time.Second):
		t.Fatal("ClearManualSoc blocked while underlying Soc was running")
	}

	v.mu.Lock()
	close(v.block)
	v.mu.Unlock()
	<-done
}

func TestManualSocInterfaces(t *testing.T) {
	v := newManualSocVehicle(40)
	w := NewManualSoc(v)

	// direct assertions on the decorator itself
	_, ok := w.(api.Vehicle)
	assert.True(t, ok, "decorator must implement api.Vehicle")
	_, ok = w.(api.ManualSocSetter)
	assert.True(t, ok, "decorator must implement api.ManualSocSetter")
	_, ok = w.(api.ManualSocStatus)
	assert.True(t, ok, "decorator must implement api.ManualSocStatus")
	assert.True(t, api.HasCap[api.ManualSocStatus](w))

	// optional interfaces via the repo mechanism api.Cap (Delegator path)
	assert.True(t, api.HasCap[api.ChargeState](w))
	assert.True(t, api.HasCap[api.VehicleClimater](w))
	assert.True(t, api.HasCap[api.Resurrector](w))
	assert.True(t, api.HasCap[api.VehicleRange](w))

	cs, ok := api.Cap[api.ChargeState](w)
	require.True(t, ok)
	status, err := cs.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusB, status)
}

func TestManualSocActive(t *testing.T) {
	v := newManualSocVehicle(40)
	w := NewManualSoc(v).(*ManualSoc)

	assert.False(t, w.ManualSocActive())

	w.SetManualSoc(66)
	assert.True(t, w.ManualSocActive())

	// frozen underlying api: override stays active
	v.setSoc(40.005, nil)
	soc, err := w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 66.0, soc)
	assert.True(t, w.ManualSocActive())

	// underlying error: override stays active
	v.setSoc(40, errors.New("api error"))
	soc, err = w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 66.0, soc)
	assert.True(t, w.ManualSocActive())

	// api recovered: override cleared
	v.setSoc(41, nil)
	soc, err = w.Soc()
	require.NoError(t, err)
	assert.Equal(t, 41.0, soc)
	assert.False(t, w.ManualSocActive())

	// explicit clear
	w.SetManualSoc(66)
	require.True(t, w.ManualSocActive())
	w.ClearManualSoc()
	assert.False(t, w.ManualSocActive())
}

func TestManualSocRefresh(t *testing.T) {
	ctrl := gomock.NewController(t)
	lp := loadpoint.NewMockAPI(ctrl)
	lp.EXPECT().RequestUpdate().Times(2)

	corevehicle.Owner = func(api.Vehicle) loadpoint.API { return lp }
	t.Cleanup(func() { corevehicle.Owner = nil })

	v := newManualSocVehicle(40)
	w := NewManualSoc(v).(*ManualSoc)

	w.SetManualSoc(66)
	w.ClearManualSoc()
}
