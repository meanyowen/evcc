package server

import (
	"testing"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
)

// fakeManualSocSetter records manual soc changes
type fakeManualSocSetter struct {
	set   []float64
	clear int
}

func (f *fakeManualSocSetter) SetManualSoc(soc float64) {
	f.set = append(f.set, soc)
}

func (f *fakeManualSocSetter) ClearManualSoc() {
	f.clear++
}

func TestVehicleSocSetName(t *testing.T) {
	for _, tt := range []struct {
		name, root, topic string
		want              string
		ok                bool
	}{
		{"webui name with colon", "evcc", "evcc/vehicles/db:1/soc/set", "db:1", true},
		{"plain name", "evcc", "evcc/vehicles/mycar/soc/set", "mycar", true},
		{"wrong root", "other", "evcc/vehicles/db:1/soc/set", "", false},
		{"wrong suffix", "evcc", "evcc/vehicles/db:1/soc/get", "", false},
		{"empty name", "evcc", "evcc/vehicles//soc/set", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			name, ok := vehicleSocSetName(tt.root, tt.topic)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, name)
		})
	}
}

func TestSetVehicleManualSoc(t *testing.T) {
	for _, tt := range []struct {
		name, payload string
		wantSet       []float64
		wantClear     int
	}{
		{"empty", "", nil, 1},
		{"space", " ", nil, 1},
		{"nil", "nil", nil, 1},
		{"NULL", "NULL", nil, 1},
		{"None", "None", nil, 1},
		{"dash", "-", nil, 1},
		{"zero", "0", []float64{0}, 0},
		{"int", "42", []float64{42}, 0},
		{"max", "100", []float64{100}, 0},
		{"padded", " 66.5 ", []float64{66.5}, 0},
		{"negative", "-1", nil, 0},
		{"over range", "101", nil, 0},
		{"text", "abc", nil, 0},
		{"NaN", "NaN", nil, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ms := &fakeManualSocSetter{}
			m := &MQTT{log: util.NewLogger("mqtt")}

			m.setVehicleManualSoc(ms, "db:1", tt.payload)

			assert.Equal(t, tt.wantSet, ms.set)
			assert.Equal(t, tt.wantClear, ms.clear)
		})
	}
}
