package db

import "testing"

func TestPackagePriceRoundTrip(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	saved, err := CreatePackageConfigured(d, &Package{Name: "priced", Direction: "oneway", PriceCents: 2990}, PackageRelationsServer, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if saved.PriceCents != 2990 {
		t.Fatalf("create price %d", saved.PriceCents)
	}
	plain, err := CreatePackage(d, "plain", 0, 0, 0, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	if plain.PriceCents != 0 {
		t.Fatalf("default price %d", plain.PriceCents)
	}
	saved.PriceCents = 0
	if err := UpdatePackage(d, saved); err != nil {
		t.Fatal(err)
	}
	got, err := GetPackage(d, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PriceCents != 0 {
		t.Fatalf("update price %d", got.PriceCents)
	}
}
