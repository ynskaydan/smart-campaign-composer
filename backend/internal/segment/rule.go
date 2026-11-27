// Package segment holds the segment rule: schema, decoder, validator,
// WHERE fragment compiler, rule text and the generation loop (D-03, D-11).
// It is pure. It does not import the database, HTTP or the SDK.
package segment

// PredicateType names one domain predicate (D-03).
type PredicateType string

const (
	AbandonedCart    PredicateType = "abandoned_cart"     // cart_add in the last N days, no purchase after the latest cart_add
	CityIn           PredicateType = "city_in"            // city is one of Cities
	PurchasedWithin  PredicateType = "purchased_within"   // purchase in the last N days
	NoPurchaseWithin PredicateType = "no_purchase_within" // no purchase in the last N days
)

// Limits checked by the validator. The API schema cannot hold them (D-03).
const (
	MinDays       = 1
	MaxDays       = 365
	MaxPredicates = 10
)

// Cities is the fixed city enum. It matches the CHECK constraint of users.city.
var Cities = []string{"istanbul", "ankara", "izmir", "bursa", "antalya",
	"adana", "konya", "gaziantep", "kocaeli", "eskisehir"}

// Predicate is one condition. Days is used by the three time predicates.
// Cities is used by city_in only.
type Predicate struct {
	Type   PredicateType `json:"type"`
	Days   int           `json:"days,omitempty"`
	Cities []string      `json:"cities,omitempty"`
}

// Rule is an AND of predicates.
type Rule struct {
	Predicates []Predicate `json:"predicates"`
}

// Kind tells which branch of the output the model chose.
type Kind string

const (
	KindRule        Kind = "rule"
	KindUnsupported Kind = "unsupported"
)

// Result is the decoded model output.
type Result struct {
	Kind   Kind
	Rule   Rule   // set when Kind is KindRule
	Reason string // set when Kind is KindUnsupported
}
