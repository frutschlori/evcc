package metrics

import (
	"cmp"
	"slices"
	"time"
)

// storedEnergyLookback bounds the history read to explain the stored energy
const storedEnergyLookback = 30 * 24 * time.Hour

// StoredEnergy is the price and co2 intensity of the energy stored in the batteries, per kWh discharged
type StoredEnergy struct {
	Price *float64 `json:"price,omitempty"` // currency/kWh
	Co2   *float64 `json:"co2,omitempty"`   // g/kWh
}

// storedCharge explains the stored energy by the most recent charges, assuming
// the oldest stored energy is discharged first
type storedCharge struct {
	remaining      float64 // kWh of charge still to explain
	cost, priced   float64
	co2, co2Energy float64
}

// walk takes the charges of the slots from newest to oldest until the remaining energy is explained
func (s *storedCharge) walk(slots []flowSlot) {
	for _, slot := range slices.Backward(slots) {
		if s.remaining <= 0 {
			return
		}

		// battery charge comes before loadpoints, so the slot's loadpoints do not change its split
		var charge [2]float64 // pv, grid
		attribute(slot, func(from, to string, energy float64) {
			switch {
			case to != Battery:
			case from == PV:
				charge[0] += energy
			case from == Grid:
				charge[1] += energy
			}
		})

		total := charge[0] + charge[1]
		if total <= 0 {
			continue
		}

		// the oldest slot needed contributes its source split
		share := min(1, s.remaining/total)
		s.remaining -= total * share

		for i, from := range []string{PV, Grid} {
			energy := charge[i] * share

			cost, priced := slot.price(from, energy)
			s.cost += cost
			s.priced += priced

			if slot.Co2 != nil {
				if from == Grid {
					s.co2 += energy * *slot.Co2
				}
				s.co2Energy += energy
			}
		}
	}
}

// result converts the cost per kWh charged into the cost per kWh discharged
func (s *storedCharge) result(efficiency float64) StoredEnergy {
	var res StoredEnergy
	if s.priced > 0 {
		res.Price = new(s.cost / s.priced / efficiency)
	}
	if s.co2Energy > 0 {
		res.Co2 = new(s.co2 / s.co2Energy / efficiency)
	}
	return res
}

// QueryStoredEnergy prices the stored energy (kWh) at what charging it cost
// before to: grid energy at the grid price, own energy at the feed-in price
// like the Energy page. Efficiency is the round trip from charge to discharge.
// Energy the history does not explain stays unpriced.
func QueryStoredEnergy(to time.Time, stored, efficiency float64) (StoredEnergy, error) {
	if stored <= 0 || efficiency <= 0 {
		return StoredEnergy{}, nil
	}

	s := storedCharge{remaining: stored / efficiency}

	// a full battery is usually explained by the first day read
	for end := to; s.remaining > 0 && to.Sub(end) < storedEnergyLookback; end = end.Add(-24 * time.Hour) {
		slots, err := sinkSlots(end.Add(-24*time.Hour), end)
		if err != nil {
			return StoredEnergy{}, err
		}

		slices.SortFunc(slots, func(a, b flowSlot) int { return cmp.Compare(a.Ts, b.Ts) })
		s.walk(slots)
	}

	return s.result(efficiency), nil
}
