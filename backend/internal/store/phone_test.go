package store_test

import (
	"fmt"
	"maps"
	"testing"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
	"gmapscraper/internal/store/storetest"
)

func TestPhoneType(t *testing.T) {
	s := storetest.Open(t)
	cases := []struct{ phone, want string }{
		{"0812-9898-8618", store.PhoneMobile},
		{"0895-3821-09819", store.PhoneMobile},
		{"081234567890", store.PhoneMobile},
		{"628123456789", store.PhoneMobile},
		{"+62 812-3456-789", store.PhoneMobile},
		{"+62 0857 1234 5678", store.PhoneMobile},
		{"(0812) 3456 789", store.PhoneMobile},
		{"(021) 54365555", store.PhoneLandline},
		{"021-5551437", store.PhoneLandline},
		{"+62 21 5551437", store.PhoneLandline},
		{"62215551437", store.PhoneLandline},
		{"(0251) 8312345", store.PhoneLandline},
		{"(0561) 73456", store.PhoneLandline},
		{"1500046", store.PhoneOther},
		{"0800-1-401-652", store.PhoneOther},
		{"0804-1-500-300", store.PhoneOther},
		{"14022", store.PhoneOther},
		// Nomor lokal tanpa kode area yang kebetulan diawali 628.
		{"6281234", store.PhoneOther},
		{"+1 415 555 0100", store.PhoneOther},
		{"+65 3123 4567", store.PhoneVoIP},
		{"", store.PhoneNone},
		{"-", store.PhoneNone},
	}
	for i, c := range cases {
		_, inserted, err := s.Insert(scraper.Place{
			Name: fmt.Sprint("n", i), Phone: c.phone, MapsURL: mapsURL(fmt.Sprintf("%x", i+1), ""),
		})
		if err != nil || !inserted {
			t.Fatal(c.phone, inserted, err)
		}
	}

	all, err := s.All()
	if err != nil || len(all) != len(cases) {
		t.Fatal(len(all), err)
	}
	got := map[string]string{}
	for _, p := range all {
		got[p.Name] = p.PhoneType
	}
	want := map[string]int{"all": len(cases)}
	for i, c := range cases {
		want[c.want]++
		if g := got[fmt.Sprint("n", i)]; g != c.want {
			t.Errorf("%q = %q, want %q", c.phone, g, c.want)
		}
	}

	counts, err := s.Counts(store.Filter{})
	if err != nil || !maps.Equal(counts.Phone, want) {
		t.Errorf("jumlah per jenis %v %v, want %v", counts.Phone, err, want)
	}
	for _, phone := range []string{store.PhoneMobile, store.PhoneLandline, store.PhoneVoIP, store.PhoneOther, store.PhoneNone} {
		list, err := s.List(store.Filter{Phone: phone})
		if err != nil || len(list) != want[phone] {
			t.Errorf("saring %s: %d %v, want %d", phone, len(list), err, want[phone])
		}
		for _, p := range list {
			if p.PhoneType != phone {
				t.Errorf("saring %s berisi %q", phone, p.Phone)
			}
		}
	}

	// Jumlah status mengikuti jenis nomor, dan sebaliknya.
	mobile, err := s.List(store.Filter{Phone: store.PhoneMobile, Limit: 1})
	if err != nil || len(mobile) != 1 {
		t.Fatal(mobile, err)
	}
	if marked, err := s.SetContacted(mobile[0].ID, true); err != nil || marked.PhoneType != store.PhoneMobile {
		t.Fatal(marked, err)
	}
	c, err := s.Counts(store.Filter{Phone: store.PhoneMobile, Status: store.StatusContacted})
	if err != nil {
		t.Fatal(err)
	}
	if c.Status["all"] != want[store.PhoneMobile] || c.Status["contacted"] != 1 || c.Status["new"] != want[store.PhoneMobile]-1 {
		t.Errorf("status %v", c.Status)
	}
	if c.Phone["all"] != 1 || c.Phone[store.PhoneMobile] != 1 || c.Phone[store.PhoneLandline] != 0 {
		t.Errorf("phone %v", c.Phone)
	}
	list, err := s.List(store.Filter{Phone: store.PhoneMobile, Status: store.StatusNew, Search: "n"})
	if err != nil || len(list) != want[store.PhoneMobile]-1 {
		t.Errorf("gabungan saringan: %d %v", len(list), err)
	}
}
