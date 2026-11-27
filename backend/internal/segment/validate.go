package segment

import "fmt"

// FieldError is one validation error. Field is a path such as predicates[1].cities[0].
type FieldError struct {
	Field   string
	Message string
}

func (e FieldError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

// Validate checks a rule. It returns all errors. An empty list means valid.
// LLM output and human input both go through this function (D-03).
func Validate(r Rule) []FieldError {
	var errs []FieldError
	add := func(field, format string, a ...any) {
		errs = append(errs, FieldError{field, fmt.Sprintf(format, a...)})
	}
	if len(r.Predicates) == 0 {
		add("predicates", "at least 1 predicate is required")
		return errs
	}
	if len(r.Predicates) > MaxPredicates {
		add("predicates", "at most %d predicates", MaxPredicates)
	}

	seen := map[PredicateType]bool{}
	var purchased, noPurchase int // days of the two purchase predicates. 0 means absent or invalid.
	for i, p := range r.Predicates {
		f := fmt.Sprintf("predicates[%d]", i)
		switch p.Type {
		case AbandonedCart, PurchasedWithin, NoPurchaseWithin:
			if p.Days < MinDays || p.Days > MaxDays {
				add(f+".days", "days must be %d..%d", MinDays, MaxDays)
			}
			if p.Cities != nil {
				add(f+".cities", "cities not allowed on %s", p.Type)
			}
			switch p.Type {
			case PurchasedWithin:
				purchased = p.Days
			case NoPurchaseWithin:
				noPurchase = p.Days
			}
		case CityIn:
			if p.Days != 0 {
				add(f+".days", "days not allowed on %s", p.Type)
			}
			if len(p.Cities) == 0 {
				add(f+".cities", "cities must not be empty")
			}
			dup := map[string]bool{}
			for j, c := range p.Cities {
				cf := fmt.Sprintf("%s.cities[%d]", f, j)
				if !isCity(c) {
					add(cf, "unknown city %q", c)
				} else if dup[c] {
					add(cf, "duplicate city %q", c)
				}
				dup[c] = true
			}
		default:
			add(f+".type", "unknown predicate %q", p.Type)
			continue
		}
		if seen[p.Type] {
			add(f+".type", "duplicate predicate %q", p.Type)
		}
		seen[p.Type] = true
	}

	// A purchase in the last a days is also in the last b days when a <= b.
	// So "purchased_within a AND no_purchase_within b" is empty. Block it.
	if purchased > 0 && noPurchase > 0 && purchased <= noPurchase {
		add("predicates", "purchased_within(%d) and no_purchase_within(%d) always 0 users: use a longer purchased_within than no_purchase_within",
			purchased, noPurchase)
	}
	return errs
}

func isCity(c string) bool {
	for _, x := range Cities {
		if x == c {
			return true
		}
	}
	return false
}
