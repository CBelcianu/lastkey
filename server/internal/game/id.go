package game

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"time"
)

// GameID identifies a finished game in the GameOver message, the database
// and the API. It is a UUIDv7: made on the game node with no database round
// trip, and sorting by ID sorts by time.
type GameID [16]byte

// NewGameID returns a UUIDv7 for a game ending at now.
func NewGameID(now time.Time) GameID {
	var id GameID
	rand.Read(id[6:]) // never fails
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(now.UnixMilli()))
	copy(id[:6], ms[2:])      // 48-bit Unix milliseconds
	id[6] = 0x70 | id[6]&0x0f // version 7
	id[8] = 0x80 | id[8]&0x3f // RFC 9562 variant
	return id
}

// String returns the standard form, e.g. 0193a0c0-1234-7abc-8def-0123456789ab.
func (id GameID) String() string {
	var b [36]byte
	hex.Encode(b[0:8], id[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], id[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], id[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], id[8:10])
	b[23] = '-'
	hex.Encode(b[24:36], id[10:16])
	return string(b[:])
}

var errBadGameID = errors.New("game ID must be a UUID like 0193a0c0-1234-7abc-8def-0123456789ab")

// ParseGameID reads the standard form that String writes.
func ParseGameID(s string) (GameID, error) {
	var id GameID
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return id, errBadGameID
	}
	h := s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:36]
	if _, err := hex.Decode(id[:], []byte(h)); err != nil {
		return id, errBadGameID
	}
	return id, nil
}
