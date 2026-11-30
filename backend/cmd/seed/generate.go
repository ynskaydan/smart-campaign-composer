package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

const (
	baseUsers      = 4900
	duplicateUsers = 100
	optedOutDups   = 20
)

// User is one row of the users table. Generated columns are not set here.
type User struct {
	ID        int64
	FirstName string
	LastName  string
	Email     *string
	Phone     *string
	City      string
	Language  string // tr or en (D-15)
}

// Consent is one row of the consents table. No row means no consent.
type Consent struct {
	UserID  int64
	Channel string
	Status  string
}

// Event is one row of the events table.
type Event struct {
	UserID     int64
	Type       string
	OccurredAt time.Time
}

// Dataset is the full seed content.
type Dataset struct {
	Users    []User
	Consents []Consent
	Events   []Event
}

type weighted struct {
	value  string
	weight int
}

var cities = []weighted{
	{"istanbul", 35}, {"ankara", 15}, {"izmir", 12}, {"bursa", 8}, {"antalya", 7},
	{"adana", 6}, {"konya", 5}, {"gaziantep", 5}, {"kocaeli", 4}, {"eskisehir", 3},
}

var firstNames = []string{
	"Ayşe", "Fatma", "Zeynep", "Elif", "Emine", "Hatice", "Merve", "Büşra", "Gül", "Özlem",
	"Işıl", "Şule", "Ahmet", "Mehmet", "Mustafa", "Ali", "Hüseyin", "İbrahim", "Ömer",
	"Yusuf", "Murat", "Çağlar", "Buğra", "Can", "Deniz",
}

// englishFirstNames are the first names of the users whose language is en (D-15).
var englishFirstNames = []string{
	"Emma", "Olivia", "Sophia", "Grace", "Hannah", "Chloe", "Lucy", "Alice",
	"James", "Oliver", "Daniel", "Henry", "Jack", "Thomas", "Samuel", "Ryan",
}

// englishShare is the percent of users with language en (D-15).
const englishShare = 15

var lastNames = []string{
	"Yılmaz", "Kaya", "Demir", "Şahin", "Çelik", "Yıldız", "Yıldırım", "Öztürk", "Aydın",
	"Özdemir", "Arslan", "Doğan", "Kılıç", "Aslan", "Çetin", "Kara", "Koç", "Kurt", "Özkan", "Şimşek",
}

var longFirstNames = []string{
	"Muhammed Abdurrahman Süleyman", "Fatma Zehra Nur-i Şükran", "Mehmet Ali Hüseyin Çağrı",
}

var asciiFold = strings.NewReplacer(
	"ç", "c", "Ç", "C", "ğ", "g", "Ğ", "G", "ı", "i", "İ", "I",
	"ö", "o", "Ö", "O", "ş", "s", "Ş", "S", "ü", "u", "Ü", "U", " ", "", "-", "",
)

func pick[T any](rng *rand.Rand, list []T) T { return list[rng.IntN(len(list))] }

func pickWeighted(rng *rand.Rand, list []weighted) string {
	total := 0
	for _, w := range list {
		total += w.weight
	}
	n := rng.IntN(total)
	for _, w := range list {
		if n < w.weight {
			return w.value
		}
		n -= w.weight
	}
	return list[len(list)-1].value
}

// generate builds the dataset. Same rng seed and same now give the same data.
// Event times are relative to now.
func generate(rng *rand.Rand, now time.Time) Dataset {
	var ds Dataset
	usedNational := map[string]bool{}
	national := map[int64]string{} // 10-digit mobile number per user, "" if none or invalid

	newNational := func() string {
		for {
			n := fmt.Sprintf("5%02d%07d", 30+rng.IntN(30), rng.IntN(10_000_000))
			if !usedNational[n] {
				usedNational[n] = true
				return n
			}
		}
	}

	for i := 1; i <= baseUsers; i++ {
		id := int64(i)
		u := User{ID: id, City: pickWeighted(rng, cities), LastName: pick(rng, lastNames)}
		switch {
		case i%500 == 0:
			u.FirstName = pick(rng, longFirstNames)
		case rng.IntN(100) == 0:
			u.FirstName = ""
		default:
			u.FirstName = pick(rng, firstNames)
		}
		if rng.IntN(100) >= 2 {
			e := emailFor(u)
			u.Email = &e
		}
		switch r := rng.IntN(100); {
		case r < 2: // no phone
		case r < 3:
			p := "12345" // invalid
			u.Phone = &p
		default:
			n := newNational()
			national[id] = n
			p := formatPhone(rng, n)
			u.Phone = &p
		}
		ds.Users = append(ds.Users, u)
	}

	// Duplicates: a new user that reuses the email or the phone of an earlier user.
	dupChannel := map[int64]string{}
	for i := 0; i < duplicateUsers; i++ {
		id := int64(baseUsers + 1 + i)
		u := User{ID: id, City: pickWeighted(rng, cities), LastName: pick(rng, lastNames), FirstName: pick(rng, firstNames)}
		if i%2 == 0 {
			src := sourceWith(rng, ds.Users, func(s User) bool { return s.Email != nil })
			e := "  " + strings.ToUpper(*src.Email) + " "
			u.Email = &e
			n := newNational()
			national[id] = n
			p := formatPhone(rng, n)
			u.Phone = &p
			dupChannel[id] = "email"
		} else {
			src := sourceWith(rng, ds.Users, func(s User) bool { return national[s.ID] != "" })
			p := formatPhone(rng, national[src.ID])
			u.Phone = &p
			national[id] = national[src.ID]
			e := emailFor(u)
			u.Email = &e
			dupChannel[id] = "sms"
		}
		ds.Users = append(ds.Users, u)
	}

	for _, u := range ds.Users {
		// On the shared channel of a duplicate user: the first 20 are opted out, the rest opted in.
		forced, forcedStatus := "", ""
		if u.ID > baseUsers {
			forced = dupChannel[u.ID]
			forcedStatus = "opted_in"
			if int(u.ID)-baseUsers <= optedOutDups {
				forcedStatus = "opted_out"
			}
		}
		for _, ch := range []string{"sms", "email"} {
			if ch == forced {
				ds.Consents = append(ds.Consents, Consent{u.ID, ch, forcedStatus})
				continue
			}
			switch r := rng.IntN(100); {
			case r < 70:
				ds.Consents = append(ds.Consents, Consent{u.ID, ch, "opted_in"})
			case r < 80:
				ds.Consents = append(ds.Consents, Consent{u.ID, ch, "opted_out"})
			}
		}
		ds.Events = append(ds.Events, eventsFor(rng, now, u.ID)...)
	}
	assignLanguages(rand.New(rand.NewPCG(rng.Uint64(), 2)), ds.Users) //nolint:gosec // Seed data must be deterministic. Not a security use.
	return ds
}

// assignLanguages gives about englishShare percent of the users the language en (D-15).
// It runs after all other data is made, with its own generator, so the other data does not change.
// A plain Turkish first name becomes an English one. An empty or a long name stays.
func assignLanguages(rng *rand.Rand, users []User) {
	turkish := map[string]bool{}
	for _, n := range firstNames {
		turkish[n] = true
	}
	for i := range users {
		users[i].Language = "tr"
		if rng.IntN(100) >= englishShare {
			continue
		}
		users[i].Language = "en"
		if turkish[users[i].FirstName] {
			users[i].FirstName = pick(rng, englishFirstNames)
		}
	}
}

func sourceWith(rng *rand.Rand, users []User, ok func(User) bool) User {
	for {
		u := pick(rng, users)
		if ok(u) {
			return u
		}
	}
}

func emailFor(u User) string {
	first := asciiFold.Replace(u.FirstName)
	if first == "" {
		first = "user"
	}
	return strings.ToLower(fmt.Sprintf("%s.%s.%d@example.com", first, asciiFold.Replace(u.LastName), u.ID))
}

// formatPhone writes a 10-digit mobile number in one of three raw formats.
func formatPhone(rng *rand.Rand, n string) string {
	switch rng.IntN(3) {
	case 0:
		return fmt.Sprintf("0%s %s %s %s", n[:3], n[3:6], n[6:8], n[8:])
	case 1:
		return "+90" + n
	default:
		return n
	}
}

// eventsFor makes the cart history of one user. Recent events are 1–25 days
// before now. Old events are 35+ days before now. No event is in the 25–35 day
// band, so a shift of the "30 days" line cannot change a segment.
func eventsFor(rng *rand.Rand, now time.Time, userID int64) []Event {
	at := func(hoursAgo int) time.Time { return now.Add(-time.Duration(hoursAgo) * time.Hour) }
	var out []Event
	add := func(typ string, hoursAgo int) { out = append(out, Event{userID, typ, at(hoursAgo)}) }

	switch r := rng.IntN(100); {
	case r < 40: // abandoned cart: recent carts, no purchase
		for n := 2 + rng.IntN(5); n > 0; n-- {
			add("cart_add", 24+rng.IntN(577)) // 24..600 h
		}
	case r < 55: // cart then purchase, both recent
		latest := 48 + rng.IntN(553) // 48..600 h ago
		for n := rng.IntN(3); n > 0; n-- {
			add("cart_add", latest+rng.IntN(600-latest+1))
		}
		add("cart_add", latest)
		add("purchase", 24+rng.IntN(latest-24)) // after the latest cart_add, 1 day ago or more
	case r < 70: // old only
		latest := 841 + rng.IntN(2040) // 841..2880 h ago
		for n := rng.IntN(4); n > 0; n-- {
			add("cart_add", latest+rng.IntN(2880-latest+1))
		}
		add("cart_add", latest)
		if rng.IntN(2) == 0 {
			add("purchase", 840+rng.IntN(latest-840))
		}
	}
	return out
}
