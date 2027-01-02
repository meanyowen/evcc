package vehicle

import (
	"math"
	"sync"

	"github.com/evcc-io/evcc/api"
	corevehicle "github.com/evcc-io/evcc/core/vehicle"
	"github.com/evcc-io/evcc/util"
)

// ManualSoc overlays a manually supplied SoC onto a vehicle until the
// underlying api recovers with a fresh value. State is in-memory only.
type ManualSoc struct {
	api.Vehicle

	log           *util.Logger
	mu            sync.Mutex
	active        bool
	manualSoc     float64
	baselineSoc   float64
	baselineValid bool
}

var (
	_ api.Battery         = (*ManualSoc)(nil)
	_ api.Delegator       = (*ManualSoc)(nil)
	_ api.ManualSocSetter = (*ManualSoc)(nil)
	_ api.ManualSocStatus = (*ManualSoc)(nil)
)

// NewManualSoc wraps v so a manual SoC override can be applied on top
func NewManualSoc(v api.Vehicle) api.Vehicle {
	return &ManualSoc{Vehicle: v, log: util.NewLogger("vehicle")}
}

// Delegate implements the api.Delegator interface
func (m *ManualSoc) Delegate() any {
	return m.Vehicle
}

// SetManualSoc activates the manual override, snapshotting the current
// underlying Soc as baseline. A failing baseline read is tolerated.
func (m *ManualSoc) SetManualSoc(soc float64) {
	// plain read, no cache bypass: the template keeps its normal polling schedule
	baseline, err := m.Vehicle.Soc()

	m.mu.Lock()
	m.manualSoc = soc
	m.baselineSoc = baseline
	m.baselineValid = err == nil
	m.active = true
	m.mu.Unlock()

	m.requestUpdate()
}

// ClearManualSoc deactivates the manual override
func (m *ManualSoc) ClearManualSoc() {
	m.mu.Lock()
	m.active = false
	m.mu.Unlock()

	m.requestUpdate()
}

// Soc implements the api.Battery interface
func (m *ManualSoc) Soc() (float64, error) {
	m.mu.Lock()
	active := m.active
	m.mu.Unlock()

	// delegate outside the lock: the underlying call may block on a slow api
	soc, err := m.Vehicle.Soc()

	if !active {
		return soc, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// override cleared while delegating
	if !m.active {
		return soc, err
	}

	if err != nil {
		return m.manualSoc, nil
	}

	// frozen api: same value as the baseline snapshot
	if m.baselineValid && math.Abs(soc-m.baselineSoc) <= 0.01 {
		return m.manualSoc, nil
	}

	// api recovered with a fresh value: drop the override
	m.active = false
	m.log.INFO.Printf("manual soc: api recovered, override cleared (real soc: %.1f%%)", soc)
	return soc, err
}

// ManualSocActive implements the api.ManualSocStatus interface
func (m *ManualSoc) ManualSocActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// requestUpdate asks the loadpoint owning this vehicle for an immediate update
func (m *ManualSoc) requestUpdate() {
	if corevehicle.Owner == nil {
		return
	}
	if lp := corevehicle.Owner(m); lp != nil {
		lp.RequestUpdate()
	}
}
