package search

import "testing"

func TestFTSQuote(t *testing.T) {
	if got := FTSQuote(`a"b`, false); got != `"a""b"` {
		t.Fatalf("FTSQuote = %q", got)
	}
	if got := FTSQuote("get", true); got != `"get"*` {
		t.Fatalf("FTSQuote prefix = %q", got)
	}
}

func TestSearchByFTSRoutingAndCase(t *testing.T) {
	db := testDB(t)
	insertSymbols(t, db, sampleSymbols())

	insensitive, err := SearchByFTS(db, "user", false, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, s := range insensitive {
		names[s.Name] = true
	}
	if !names["getUserName"] || !names["userhelper"] {
		t.Fatalf("trigram substring recall = %v", names)
	}

	sensitive, err := SearchByFTS(db, "user", true, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sensitive) != 1 || sensitive[0].Name != "userhelper" {
		t.Fatalf("case-sensitive filter = %v", sensitive)
	}

	short, err := SearchByFTS(db, "io", false, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(short) != 1 || short[0].Name != "io" {
		t.Fatalf("1-2 char aux routing = %v", short)
	}
}

func TestSearchByFTSKindFilter(t *testing.T) {
	db := testDB(t)
	insertSymbols(t, db, sampleSymbols())
	got, err := SearchByFTS(db, "user", false, "function", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got {
		if s.Kind != "function" {
			t.Fatalf("kind filter leaked %q", s.Kind)
		}
	}
}
