// SPDX-License-Identifier: MIT

package pairing

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"

	"beholder-core/beholder/internal/naming"
)

func testLink(host string) Link {
	return Link{
		Host:        host,
		Port:        8787,
		ServerID:    "srv_ab12cd34",
		Token:       bytes.Repeat([]byte{0xA5}, 16),
		Fingerprint: bytes.Repeat([]byte{0x5A}, fingerprintLen),
	}
}

func TestEncodeDecode(t *testing.T) {
	hosts := []string{
		"203.0.113.10",
		"2001:db8::1",
		"monitor.example.com",
	}
	for _, host := range hosts {
		original := testLink(host)
		payload, err := original.Encode()
		if err != nil {
			t.Fatalf("%s: encode: %v", host, err)
		}
		if !strings.HasPrefix(payload, Prefix) {
			t.Fatalf("%s: payload = %q, missing prefix", host, payload)
		}

		decoded, err := Decode(payload)
		if err != nil {
			t.Fatalf("%s: decode: %v", host, err)
		}
		if decoded.Host != original.Host {
			t.Fatalf("host = %q, want %q", decoded.Host, original.Host)
		}
		if decoded.Port != original.Port {
			t.Fatalf("port = %d, want %d", decoded.Port, original.Port)
		}
		if decoded.ServerID != original.ServerID {
			t.Fatalf("server ID = %q, want %q", decoded.ServerID, original.ServerID)
		}
		if !bytes.Equal(decoded.Token, original.Token) {
			t.Fatalf("token mismatch")
		}
		if !bytes.Equal(decoded.Fingerprint, original.Fingerprint) {
			t.Fatalf("fingerprint mismatch")
		}
	}
}

func TestDecodeV1(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteByte(payloadVersion1)
	buf.WriteByte(hostIPv4)
	buf.Write([]byte{203, 0, 113, 10})
	var port [2]byte
	binary.BigEndian.PutUint16(port[:], 8787)
	buf.Write(port[:])
	buf.WriteByte(16)
	buf.Write(bytes.Repeat([]byte{0xA5}, 16))
	buf.Write(bytes.Repeat([]byte{0x5A}, fingerprintLen))

	payload := Prefix + base64.RawURLEncoding.EncodeToString(buf.Bytes())
	link, err := Decode(payload)
	if err != nil {
		t.Fatalf("decode v1: %v", err)
	}
	if link.ServerID != "" {
		t.Fatalf("v1 server ID = %q, want empty", link.ServerID)
	}
	if link.Host != "203.0.113.10" || link.Port != 8787 {
		t.Fatalf("v1 link = %+v", link)
	}
}

func TestEncodeDecodeMDNSHost(t *testing.T) {
	link := testLink("")
	payload, err := link.Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := Decode(payload)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := naming.MDNSHost(link.ServerID)
	if decoded.Host != want {
		t.Fatalf("host = %q, want %q", decoded.Host, want)
	}
}

func TestPayloadIsSmall(t *testing.T) {
	payload, err := testLink("").Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	// 1 version + 1 type + 0 host + 2 port + 1 sid len + 12 sid +
	// 1 token len + 16 token + 16 fp = 50 bytes; base64url + prefix is 71.
	if len(payload) > 75 {
		t.Fatalf("payload length = %d, want <= 75", len(payload))
	}
}

func TestDecodeRejectsBadPayloads(t *testing.T) {
	cases := []string{
		"",
		"beholder://pair?x=1",
		Prefix,
		Prefix + "!!!",
	}
	for _, payload := range cases {
		if _, err := Decode(payload); err == nil {
			t.Fatalf("Decode(%q) unexpectedly succeeded", payload)
		}
	}
}
