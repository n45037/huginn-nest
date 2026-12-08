// Huginn Nest — a self-hosted, single-binary, Discord-like community server for the Huginn network.
// Copyright (C) 2026 Artemii Fedotov (n45037)
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package protocol

import (
	"testing"
	"time"
)

func TestTimestampRoundTrip(t *testing.T) {
	t.Parallel()

	original := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	formatted := FormatTimestamp(original)
	if formatted != "2026-12-08T12:00:00.000Z" {
		t.Fatalf("FormatTimestamp = %q", formatted)
	}

	parsed, err := ParseTimestamp(formatted)
	if err != nil {
		t.Fatalf("ParseTimestamp: %v", err)
	}
	if !parsed.Equal(original) {
		t.Fatalf("parsed = %s, want %s", parsed, original)
	}
}

func TestTimestampTruncatesToMilliseconds(t *testing.T) {
	t.Parallel()

	value := time.Date(2026, 12, 8, 12, 0, 0, 123456789, time.UTC)
	if got := FormatTimestamp(value); got != "2026-12-08T12:00:00.123Z" {
		t.Fatalf("FormatTimestamp = %q", got)
	}
}

func TestParseTimestampAcceptsOffset(t *testing.T) {
	t.Parallel()

	parsed, err := ParseTimestamp("2026-12-08T13:00:00+01:00")
	if err != nil {
		t.Fatalf("ParseTimestamp: %v", err)
	}
	if want := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC); !parsed.Equal(want) {
		t.Fatalf("parsed = %s, want %s", parsed, want)
	}
}

func TestParseTimestampRejectsGarbage(t *testing.T) {
	t.Parallel()

	if _, err := ParseTimestamp("yesterday"); err == nil {
		t.Fatal("expected an error")
	}
}
