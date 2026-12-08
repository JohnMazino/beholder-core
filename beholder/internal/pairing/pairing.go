// SPDX-License-Identifier: MIT

package pairing

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net"
	"strings"

	"github.com/skip2/go-qrcode"

	"beholder-core/beholder/internal/naming"
)

// Prefix identifies the compact pairing payload.
const Prefix = "bh1:"

const (
	payloadVersion  = 2
	payloadVersion1 = 1
	fingerprintLen  = 16
)

const (
	hostIPv4 = 0
	hostName = 1
	hostIPv6 = 2
	hostMDNS = 3 // host is derived from the server ID: beholder-<id>.local
)

// Link is the compact pairing payload placed in the QR code.
//
// The encoded form is "bh1:" followed by raw base64url data:
//
//	[0]      version (2)
//	[1]      host type: 0 = IPv4, 1 = hostname, 2 = IPv6
//	[2..]    host: 4 bytes, or 1 length byte + name, or 16 bytes
//	[..]     port: uint16 big-endian
//	[..]     server ID length: uint8
//	[..]     server ID: bytes (e.g. "srv_ab12cd34"), used to match mDNS
//	[..]     token length: uint8
//	[..]     token: N raw bytes (the app base64url-encodes it for Bearer auth)
//	[..]     certificate fingerprint: first 16 bytes of SHA-256(cert DER)
//
// Version 1 payloads (without server ID) are still accepted by Decode.
type Link struct {
	Host        string
	Port        int
	ServerID    string
	Token       []byte
	Fingerprint []byte
}

func (l Link) Encode() (string, error) {
	if l.Port <= 0 || l.Port > 65535 {
		return "", fmt.Errorf("pairing: invalid port %d", l.Port)
	}
	if len(l.Token) == 0 || len(l.Token) > 255 {
		return "", fmt.Errorf("pairing: token must be 1..255 bytes")
	}
	if len(l.Fingerprint) != fingerprintLen {
		return "", fmt.Errorf("pairing: fingerprint must be %d bytes", fingerprintLen)
	}
	if l.ServerID == "" || len(l.ServerID) > 255 {
		return "", fmt.Errorf("pairing: server ID must be 1..255 bytes")
	}

	var buf bytes.Buffer
	buf.WriteByte(payloadVersion)

	if l.Host == "" {
		buf.WriteByte(hostMDNS)
	} else {
		ip := net.ParseIP(l.Host)
		switch {
		case ip != nil && ip.To4() != nil:
			buf.WriteByte(hostIPv4)
			buf.Write(ip.To4())
		case ip != nil && ip.To16() != nil:
			buf.WriteByte(hostIPv6)
			buf.Write(ip.To16())
		default:
			if len(l.Host) > 255 {
				return "", fmt.Errorf("pairing: host name is too long")
			}
			buf.WriteByte(hostName)
			buf.WriteByte(byte(len(l.Host)))
			buf.WriteString(l.Host)
		}
	}

	var port [2]byte
	binary.BigEndian.PutUint16(port[:], uint16(l.Port))
	buf.Write(port[:])
	buf.WriteByte(byte(len(l.ServerID)))
	buf.WriteString(l.ServerID)
	buf.WriteByte(byte(len(l.Token)))
	buf.Write(l.Token)
	buf.Write(l.Fingerprint)

	return Prefix + base64.RawURLEncoding.EncodeToString(buf.Bytes()), nil
}

// Decode parses a payload produced by Encode. It is exported so the wire
// format can be tested and used as a reference for the mobile app.
func Decode(payload string) (Link, error) {
	var link Link

	if !strings.HasPrefix(payload, Prefix) {
		return link, fmt.Errorf("pairing: missing %q prefix", Prefix)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(payload, Prefix))
	if err != nil {
		return link, fmt.Errorf("pairing: invalid base64: %w", err)
	}
	if len(raw) < 2 || (raw[0] != payloadVersion && raw[0] != payloadVersion1) {
		return link, fmt.Errorf("pairing: unsupported payload version")
	}
	version := raw[0]

	i := 2
	fromMDNS := false
	switch raw[1] {
	case hostMDNS:
		fromMDNS = true
	case hostIPv4:
		if len(raw) < i+4 {
			return link, fmt.Errorf("pairing: truncated IPv4 host")
		}
		link.Host = net.IP(raw[i : i+4]).String()
		i += 4
	case hostIPv6:
		if len(raw) < i+16 {
			return link, fmt.Errorf("pairing: truncated IPv6 host")
		}
		link.Host = net.IP(raw[i : i+16]).String()
		i += 16
	case hostName:
		if len(raw) < i+1 {
			return link, fmt.Errorf("pairing: truncated host name")
		}
		nameLen := int(raw[i])
		i++
		if len(raw) < i+nameLen {
			return link, fmt.Errorf("pairing: truncated host name")
		}
		link.Host = string(raw[i : i+nameLen])
		i += nameLen
	default:
		return link, fmt.Errorf("pairing: unknown host type %d", raw[1])
	}

	if len(raw) < i+2 {
		return link, fmt.Errorf("pairing: truncated payload")
	}
	link.Port = int(binary.BigEndian.Uint16(raw[i : i+2]))
	i += 2

	if version == payloadVersion {
		if len(raw) < i+1 {
			return link, fmt.Errorf("pairing: truncated server ID")
		}
		sidLen := int(raw[i])
		i++
		if sidLen == 0 || len(raw) < i+sidLen+1+fingerprintLen {
			return link, fmt.Errorf("pairing: invalid server ID length")
		}
		link.ServerID = string(raw[i : i+sidLen])
		i += sidLen
	}

	if fromMDNS {
		if link.ServerID == "" {
			return link, fmt.Errorf("pairing: mDNS host requires a server ID")
		}
		link.Host = naming.MDNSHost(link.ServerID)
	}

	if len(raw) < i+1+fingerprintLen {
		return link, fmt.Errorf("pairing: truncated token")
	}
	tokenLen := int(raw[i])
	i++
	if tokenLen == 0 || len(raw) < i+tokenLen+fingerprintLen {
		return link, fmt.Errorf("pairing: invalid token length")
	}
	link.Token = append([]byte(nil), raw[i:i+tokenLen]...)
	i += tokenLen

	link.Fingerprint = append([]byte(nil), raw[i:i+fingerprintLen]...)
	i += fingerprintLen

	if i != len(raw) {
		return link, fmt.Errorf("pairing: trailing data")
	}
	return link, nil
}

func (l Link) ASCII() (string, error) { return l.ASCIIWith(qrcode.Medium) }

func (l Link) ASCIIWith(level qrcode.RecoveryLevel) (string, error) {
	payload, err := l.Encode()
	if err != nil {
		return "", err
	}
	qr, err := qrcode.New(payload, level)
	if err != nil {
		return "", fmt.Errorf("build QR code: %w", err)
	}
	return qr.ToSmallString(false), nil
}

func (l Link) PNG(size int) ([]byte, error) { return l.PNGWith(size, qrcode.Medium) }

func (l Link) PNGWith(size int, level qrcode.RecoveryLevel) ([]byte, error) {
	payload, err := l.Encode()
	if err != nil {
		return nil, err
	}
	qr, err := qrcode.New(payload, level)
	if err != nil {
		return nil, fmt.Errorf("build QR code: %w", err)
	}
	return qr.PNG(size)
}
