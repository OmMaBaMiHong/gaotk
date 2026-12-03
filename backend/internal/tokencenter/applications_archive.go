package tokencenter

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

type archivedApplication struct {
	Application
	ReceiptHash string `json:"receiptHash"`
}

type ApplicationImportResult struct {
	Existing int
	New      int
}

// ReconcileApplicationArchive preserves the original receipt digest and issue time.
// PostgreSQL allocates IDs; the old file's IDs are local to its installation.
func (s *SQLStore) ReconcileApplicationArchive(ctx context.Context, file io.Reader, apply bool) (ApplicationImportResult, error) {
	var archive struct {
		Items []archivedApplication `json:"items"`
	}
	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&archive); err != nil || archive.Items == nil {
		return ApplicationImportResult{}, fmt.Errorf("invalid application archive")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return ApplicationImportResult{}, fmt.Errorf("unexpected trailing archive data")
	}

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !apply})
	if err != nil {
		return ApplicationImportResult{}, err
	}
	defer tx.Rollback()
	var result ApplicationImportResult
	seen := make(map[string]bool)
	for _, row := range archive.Items {
		digest, err := hex.DecodeString(row.ReceiptHash)
		if err != nil || len(digest) != 32 || seen[row.ReceiptHash] || row.ID < 1 || row.Revision < 1 || row.CreatedAt.IsZero() || row.UpdatedAt.Before(row.CreatedAt) || !applicationStatus(row.Status) {
			return ApplicationImportResult{}, fmt.Errorf("invalid or duplicate archived record (local ID %d)", row.ID)
		}
		seen[row.ReceiptHash] = true
		// Legacy submissions with no domain selection stored an empty listing.
		if row.Listing != nil && row.Listing.Domain == "" {
			row.Listing = nil
		}
		input, err := normalizeApplication(row.ApplicationInput)
		if err != nil {
			return ApplicationImportResult{}, fmt.Errorf("invalid archived application (local ID %d)", row.ID)
		}
		request, state, err := applicationJSON(input, row.ApplicationState)
		if err != nil {
			return ApplicationImportResult{}, err
		}
		if apply {
			insert, err := tx.ExecContext(ctx, `INSERT INTO tokencenter_applications(receipt_hash,request,state,revision,created_at,updated_at)
				VALUES($1,$2::jsonb,$3::jsonb,$4,$5,$6) ON CONFLICT(receipt_hash) DO NOTHING`, row.ReceiptHash, string(request), string(state), row.Revision, row.CreatedAt, row.UpdatedAt)
			if err != nil {
				return ApplicationImportResult{}, err
			}
			n, err := insert.RowsAffected()
			if err != nil {
				return ApplicationImportResult{}, err
			}
			if n == 1 {
				result.New++
				continue
			}
		}
		var same bool
		err = tx.QueryRowContext(ctx, `SELECT request=$2::jsonb AND created_at=$3 AND (revision>$4 OR (revision=$4 AND state=$5::jsonb)) FROM tokencenter_applications WHERE receipt_hash=$1`, row.ReceiptHash, string(request), row.CreatedAt, row.Revision, string(state)).Scan(&same)
		switch {
		case !apply && errors.Is(err, sql.ErrNoRows):
			result.New++
		case err != nil:
			return ApplicationImportResult{}, err
		case !same:
			return ApplicationImportResult{}, fmt.Errorf("archive conflict (local ID %d); no records imported", row.ID)
		default:
			result.Existing++
		}
	}
	if err := tx.Commit(); err != nil {
		return ApplicationImportResult{}, err
	}
	return result, nil
}
