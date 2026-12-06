package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"os"

	"github.com/QuantumNous/new-api/pkg/billingprojection"
)

const (
	pinnedQualificationTransport = "pinned-qualification"
	pinnedWriterMaxCABytes       = 64 << 10
)

var errPinnedWriterTrust = errors.New("invalid isolated ClickHouse writer trust")

// This path is supplied only by the explicitly approved operator. Do not
// search system trust stores, read URLs, or log the inventory path or PEM.
func loadPinnedWriterTrust(path, leafHex string) (*billingprojection.ClickHouseWriterTLS, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > pinnedWriterMaxCABytes {
		return nil, errPinnedWriterTrust
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errPinnedWriterTrust
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		_ = file.Close()
		return nil, errPinnedWriterTrust
	}
	raw, readErr := io.ReadAll(io.LimitReader(file, pinnedWriterMaxCABytes+1))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return nil, errPinnedWriterTrust
	}
	return parsePinnedWriterTrust(raw, leafHex)
}

func parsePinnedWriterTrust(raw []byte, leafHex string) (*billingprojection.ClickHouseWriterTLS, error) {
	if len(raw) < 1 || len(raw) > pinnedWriterMaxCABytes || len(leafHex) != 2*sha256.Size {
		return nil, errPinnedWriterTrust
	}
	var leaf [sha256.Size]byte
	if n, err := hex.Decode(leaf[:], []byte(leafHex)); err != nil || n != len(leaf) ||
		leaf == ([sha256.Size]byte{}) || hex.EncodeToString(leaf[:]) != leafHex {
		return nil, errPinnedWriterTrust
	}
	roots := x509.NewCertPool()
	count := 0
	for rest := bytes.TrimSpace(raw); len(rest) > 0; rest = bytes.TrimSpace(rest) {
		// pem.Decode may skip malformed blocks. Give it one complete section
		// rather than letting a later valid root hide a malformed earlier one.
		begin := []byte("-----BEGIN CERTIFICATE-----")
		end := []byte("-----END CERTIFICATE-----")
		stop := bytes.Index(rest, end)
		if !bytes.HasPrefix(rest, begin) || stop < 0 {
			return nil, errPinnedWriterTrust
		}
		next := stop + len(end)
		section := rest[:next]
		if bytes.Count(section, begin) != 1 {
			return nil, errPinnedWriterTrust
		}
		block, trailing := pem.Decode(section)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 || len(trailing) != 0 {
			return nil, errPinnedWriterTrust
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.BasicConstraintsValid || !cert.IsCA {
			return nil, errPinnedWriterTrust
		}
		roots.AddCert(cert)
		count++
		rest = rest[next:]
	}
	if count == 0 {
		return nil, errPinnedWriterTrust
	}
	return &billingprojection.ClickHouseWriterTLS{Roots: roots, LeafSHA256: leaf}, nil
}
