package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMakersIn(t *testing.T) {
	for text, want := range map[string]maker{
		"OpenSSL 3.5.10 5 Aug 2026":                              {"OpenSSL 3.5.10", repaired},
		"OpenSSL 3.0.19  1 Sep 2025":                             {"OpenSSL 3.0.19", repaired},
		"OpenSSL 4.1.1 1 Dec 2026":                               {"OpenSSL 4.1.1", repaired},
		"OpenSSL 4.2.0 1 Apr 2027":                               {"OpenSSL 4.2.0", secret},
		"OpenSSL 1.1.1w  11 Sep 2023":                            {"OpenSSL 1.1.1w", secret},
		"OpenSSL 1.1.1 (compatible; BoringSSL)":                  {"BoringSSL", secret},
		"LibreSSL 3.9.2":                                         {"LibreSSL 3.9", secret},
		"https://nodejs.org/download/release/v26.1.0/":           {"Node 26", repaired},
		"unofficial-builds.nodejs.org/download/release/v27.0.0/": {"Node 27", secret},
		"\xff Go buildinf:\x08\x02":                              {"Go's math/rand", playful},
	} {
		found := makersIn([]byte("needs OpenSSL 3 or OpenSSL later\x00" + text + "\x00"))
		if len(found) != 1 || found[0] != want {
			t.Errorf("%q: %v", text, found)
		}
	}
	if found := makersIn([]byte("OpenSSL is not here, nor LibreSSL ")); len(found) != 0 {
		t.Error(found)
	}
}

func TestFunction(t *testing.T) {
	files, _ := filepath.Glob("/usr/lib/*/libcrypto.so.3")
	if len(files) == 0 {
		t.Skip("there is no OpenSSL here")
	}
	whole, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if at := function(whole, "EVP_PKEY_generate"); at.to < at.from+100 || at.to > uint64(len(whole)) {
		t.Error("the function that makes keys was not found: ", at)
	}
	if function(whole, "nothing") != (span{}) || function([]byte("no program"), "nothing") != (span{}) {
		t.Error("found what is not there")
	}
}
