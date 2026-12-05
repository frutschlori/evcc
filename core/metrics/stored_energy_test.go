package metrics

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoredCharge(t *testing.T) {
	const eta = 0.9

	for _, tc := range []struct {
		name   string
		slots  []flowSlot // oldest first
		stored float64
		price  *float64
		co2    *float64
	}{
		{
			"grid charge",
			[]flowSlot{{GridIn: 10, BatIn: 10, Grid: new(0.2), FeedIn: new(0.0), Co2: new(400.0)}},
			9,
			new(0.2 / eta), new(400 / eta),
		},
		{
			"pv charge at feed-in price, no co2",
			[]flowSlot{{PV: 10, BatIn: 10, Grid: new(0.3), FeedIn: new(0.08), Co2: new(300.0)}},
			9,
			new(0.08 / eta), new(0.0),
		},
		{
			"most recent charges first",
			[]flowSlot{
				{GridIn: 10, BatIn: 10, Grid: new(0.4)},
				{GridIn: 10, BatIn: 10, Grid: new(0.2)},
			},
			9,
			new(0.2 / eta), nil,
		},
		{
			"oldest slot needed contributes its source split",
			[]flowSlot{
				{PV: 5, GridIn: 5, BatIn: 10, Grid: new(0.4), FeedIn: new(0.1)},
				{GridIn: 10, BatIn: 10, Grid: new(0.2)},
			},
			13.5,
			new((10*0.2 + 2.5*0.4 + 2.5*0.1) / 15 / eta), nil,
		},
		{
			"discharge and home consumption are no charge",
			[]flowSlot{
				{PV: 3, Home: 2, BatIn: 1, Grid: new(0.3), FeedIn: new(0.05)},
				{BatOut: 5, Home: 5, Grid: new(0.3), FeedIn: new(0.05)},
			},
			0.9,
			new(0.05 / eta), nil,
		},
		{
			"charge without tariff explains energy unpriced",
			[]flowSlot{
				{GridIn: 10, BatIn: 10, Grid: new(0.2)},
				{GridIn: 5, BatIn: 5},
			},
			9,
			new(0.2 / eta), nil,
		},
		{
			"no charge",
			[]flowSlot{{GridIn: 1, Home: 1, Grid: new(0.3)}},
			9,
			nil, nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := storedCharge{remaining: tc.stored / eta}
			s.walk(tc.slots)
			res := s.result(eta)

			assertValue(t, tc.price, res.Price)
			assertValue(t, tc.co2, res.Co2)
		})
	}
}

func assertValue(t *testing.T, expected, actual *float64) {
	t.Helper()
	if expected == nil {
		assert.Nil(t, actual)
		return
	}
	if assert.NotNil(t, actual) {
		assert.InDelta(t, *expected, *actual, 1e-9)
	}
}

func TestQueryStoredEnergy(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, SetupSchema())

	entities := make(map[string]entity)
	for _, group := range []string{PV, Grid, Battery, Home} {
		e := entity{Name: group, Group: group}
		require.NoError(t, db.Instance.FirstOrCreate(&e, entity{Name: group}).Error)
		entities[group] = e
	}

	to := time.Date(2026, 9, 2, 12, 0, 0, 0, time.Local)

	// grid charge the night before last, read with the second day
	night := to.Add(-30 * time.Hour)
	require.NoError(t, persist(entities[Grid], night, 10, 0, nil, false))
	require.NoError(t, persist(entities[Battery], night, 10, 0, nil, false))
	require.NoError(t, PersistTariffs(night, new(0.2), new(0.0), new(400.0), nil))

	// pv charge this morning
	morning := to.Add(-2 * time.Hour)
	require.NoError(t, persist(entities[PV], morning, 6, 0, nil, false))
	require.NoError(t, persist(entities[Home], morning, 1, 0, nil, false))
	require.NoError(t, persist(entities[Battery], morning, 5, 0, nil, false))
	require.NoError(t, PersistTariffs(morning, new(0.3), new(0.1), new(300.0), nil))

	// discharge in between
	evening := to.Add(-20 * time.Hour)
	require.NoError(t, persist(entities[Battery], evening, 0, 4, nil, false))
	require.NoError(t, persist(entities[Home], evening, 4, 0, nil, false))

	const eta = 0.9

	res, err := QueryStoredEnergy(to, 9, eta)
	require.NoError(t, err)
	assertValue(t, new((5*0.1+5*0.2)/10/eta), res.Price)
	assertValue(t, new(5*400.0/10/eta), res.Co2)

	res, err = QueryStoredEnergy(to, 0, eta)
	require.NoError(t, err)
	assert.Equal(t, StoredEnergy{}, res)
}
