package segment

import (
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // Europe/Istanbul must load in a minimal image (D-06).
)

// Fragment is a WHERE fragment with its arguments. It never holds a value.
// The alias of the users table is u.
type Fragment struct {
	SQL  string
	Args []any
}

var istanbul = mustLoadIstanbul()

func mustLoadIstanbul() *time.Location {
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		panic(err)
	}
	return loc
}

// Fixed SQL fragments. %s is replaced only by a placeholder such as $3, never by a value.
const (
	sqlCityIn = `u.city = ANY(%s::text[])`

	sqlPurchasedWithin = `EXISTS (SELECT 1 FROM events e WHERE e.user_id = u.id AND e.type = 'purchase' AND e.occurred_at >= %s)`

	sqlNoPurchaseWithin = `NOT EXISTS (SELECT 1 FROM events e WHERE e.user_id = u.id AND e.type = 'purchase' AND e.occurred_at >= %s)`

	// D-03: at least one cart_add in the window, and no purchase after the latest cart_add.
	sqlAbandonedCart = `(EXISTS (SELECT 1 FROM events e WHERE e.user_id = u.id AND e.type = 'cart_add' AND e.occurred_at >= %s)` +
		` AND NOT EXISTS (SELECT 1 FROM events p WHERE p.user_id = u.id AND p.type = 'purchase'` +
		` AND p.occurred_at > (SELECT max(c.occurred_at) FROM events c WHERE c.user_id = u.id AND c.type = 'cart_add')))`
)

// Compile turns a validated rule into a WHERE fragment. Placeholders start at
// $firstArg. "Last N days" is counted on the Europe/Istanbul calendar (D-06).
// Compile does not validate. Call Validate first.
func Compile(r Rule, now time.Time, firstArg int) (Fragment, error) {
	if len(r.Predicates) == 0 {
		return Fragment{}, errors.New("segment: empty rule")
	}
	if firstArg < 1 {
		return Fragment{}, errors.New("segment: firstArg must be >= 1")
	}
	local := now.In(istanbul)
	var parts []string
	var args []any
	n := firstArg
	for _, p := range r.Predicates {
		ph := fmt.Sprintf("$%d", n)
		var tmpl string
		var arg any
		switch p.Type {
		case CityIn:
			tmpl, arg = sqlCityIn, append([]string(nil), p.Cities...)
		case PurchasedWithin:
			tmpl, arg = sqlPurchasedWithin, local.AddDate(0, 0, -p.Days)
		case NoPurchaseWithin:
			tmpl, arg = sqlNoPurchaseWithin, local.AddDate(0, 0, -p.Days)
		case AbandonedCart:
			tmpl, arg = sqlAbandonedCart, local.AddDate(0, 0, -p.Days)
		default:
			return Fragment{}, fmt.Errorf("segment: unknown predicate %q", p.Type)
		}
		parts = append(parts, fmt.Sprintf(tmpl, ph))
		args = append(args, arg)
		n++
	}
	if len(parts) == 1 {
		return Fragment{SQL: parts[0], Args: args}, nil
	}
	return Fragment{SQL: "(" + strings.Join(parts, ") AND (") + ")", Args: args}, nil
}
