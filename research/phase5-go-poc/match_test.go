package main

import "testing"

func TestMatchesPrinterByPaddedName(t *testing.T) {
	// the printer advertises its name space-padded; trimmed it must match.
	if !matchesPrinter("9523A_1AE5        ", "1e69e259-0979-691e-b86d-c6bd6be11eb9", "") {
		t.Fatal("space-padded name should match")
	}
}

func TestMatchesPrinterByAddressCaseInsensitive(t *testing.T) {
	// scan prints the UUID lowercase; --addr may be given uppercase (README).
	if !matchesPrinter("", "1e69e259-0979-691e-b86d-c6bd6be11eb9", "1E69E259-0979-691E-B86D-C6BD6BE11EB9") {
		t.Fatal("address should match case-insensitively")
	}
}

func TestMatchesPrinterRejectsOtherDevices(t *testing.T) {
	if matchesPrinter("S38 DBA8 LE", "ff03798d-0cdc-9bba-79fc-2baccdb24ef4", "") {
		t.Fatal("unrelated device should not match by name")
	}
}

func TestMatchesPrinterAddressTakesPrecedence(t *testing.T) {
	// when --addr is given, a name match must NOT cause a false positive on a
	// different address.
	if matchesPrinter("9523A_1AE5        ", "deadbeef-0000-0000-0000-000000000000", "1e69e259-0979-691e-b86d-c6bd6be11eb9") {
		t.Fatal("wrong address must not match even with the right name")
	}
}
