package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestSafeFileName(t *testing.T) {
	for in, want := range map[string]string{
		"holiday (2).jpg": "holiday (2).jpg", "": "file", "...": "file", "../../.bashrc": "bashrc", `..\..\Startup\x.bat`: "x.bat",
		"C:x.exe": "C_x.exe", "a.txt:hidden.exe": "a.txt_hidden.exe", "nul.txt": "_nul.txt", "COM1": "_COM1", "computer.txt": "computer.txt",
		"x.exe. . ": "x.exe", "invoice\u202efdp.exe": "invoicefdp.exe",
	} {
		if got := safeFileName(in); got != want {
			t.Errorf("%q: %q, not %q", in, got, want)
		}
	}
}

func TestPublicAddr(t *testing.T) {
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "100.128.0.1", "2606:4700::1111", "::ffff:1.1.1.1"} {
		if !publicAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s is public", s)
		}
	}
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.213", "172.16.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "255.255.255.255",
		"::1", "::", "fe80::1", "fd00::1", "::ffff:192.168.1.1", "64:ff9b::7f00:1", "2002:c0a8:101::1"} {
		if publicAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s isn't public", s)
		}
	}
	// And that it's really asked: a server right here isn't reached.
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	if p, _ := makeLinkPreview(context.Background(), &http.Client{Transport: publicOnly}, srv.URL+"/"); p != nil || hit {
		t.Error("a link reached into this computer")
	}
}

func TestSameAsPacked(t *testing.T) {
	var gz bytes.Buffer
	data := bytes.Repeat([]byte("ffmpeg!"), 30000) // more than one buffer
	w := gzip.NewWriter(&gz)
	w.Write(data)
	w.Close()
	p := filepath.Join(t.TempDir(), "ffmpeg")
	try := func(d []byte) bool { os.WriteFile(p, d, 0o600); return sameAsPacked(gz.Bytes(), p) }
	swapped := bytes.Clone(data)
	swapped[len(swapped)-1] ^= 1
	if sameAsPacked(gz.Bytes(), p) || !try(data) || try(swapped) || try(data[:len(data)-1]) || try(append(bytes.Clone(data), 0)) {
		t.Error("an unpacked file that isn't ours was taken for it")
	}
}
