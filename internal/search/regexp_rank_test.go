package search

import "testing"

func TestSearchByRegexp(t *testing.T) {
	db := testDB(t)
	insertSymbols(t, db, sampleSymbols())

	got, err := SearchByRegexp(db, `^get`, false, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "getUserName" {
		t.Fatalf("regexp result = %v", got)
	}
	got, err = SearchByRegexp(db, `^GET`, false, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "getUserName" {
		t.Fatalf("case-insensitive regexp result = %v", got)
	}
}

func TestFuzzyScore(t *testing.T) {
	score, ok := fuzzyScore("gun", "getusername")
	if !ok || score <= 0 {
		t.Fatalf("fuzzyScore = %d, %v", score, ok)
	}
	if _, ok := fuzzyScore("xyz", "getusername"); ok {
		t.Fatal("non-matching pattern must fail")
	}
}

func TestSearchFuzzy(t *testing.T) {
	db := testDB(t)
	insertSymbols(t, db, sampleSymbols())
	got, err := SearchFuzzy(db, "gun", false, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].Name != "getUserName" {
		t.Fatalf("fuzzy result = %v", got)
	}
}
