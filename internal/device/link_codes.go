package device

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrLinkCodeInvalid   = errors.New("device link code is unavailable")
	ErrLinkOwnCode       = errors.New("cannot use a code on its issuing device")
	ErrLinkAlreadyLinked = errors.New("joining device belongs to another group")
	linkCodeEncoding     = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ")
)

type LinkCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

// NormalizeLinkCode returns the stored form, or an empty string for invalid input.
func NormalizeLinkCode(input string) string {
	code := strings.Map(func(symbol rune) rune {
		switch {
		case symbol == '-' || unicode.IsSpace(symbol):
			return -1
		case symbol == 'I' || symbol == 'L':
			return '1'
		case symbol == 'O':
			return '0'
		default:
			return symbol
		}
	}, strings.ToUpper(input))
	if len(code) != 8 {
		return ""
	}
	if _, err := linkCodeEncoding.DecodeString(code); err != nil {
		return ""
	}
	return code
}

// IssueLinkCode replaces the issuer's previous code.
func (r *Repository) IssueLinkCode(ctx context.Context, fingerprint string) (LinkCode, error) {
	const issue = `INSERT INTO device_link_codes (code, device_fingerprint, expires_at)
		VALUES ($1, $2, now() + interval '10 minutes')
		ON CONFLICT (device_fingerprint) DO UPDATE
		SET code = EXCLUDED.code, expires_at = EXCLUDED.expires_at
		WHERE device_link_codes.code <> EXCLUDED.code
		RETURNING expires_at`
	var result LinkCode
	for range 3 {
		var random [5]byte
		if _, err := rand.Read(random[:]); err != nil {
			return LinkCode{}, err
		}
		code := linkCodeEncoding.EncodeToString(random[:])
		err := r.db.QueryRow(ctx, issue, code, fingerprint).Scan(&result.ExpiresAt)
		if err == nil {
			result.Code = code[:4] + "-" + code[4:]
			result.ExpiresAt = result.ExpiresAt.UTC()
			return result, nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "device_link_codes_pkey" {
			return LinkCode{}, err
		}
	}
	return LinkCode{}, errors.New("could not allocate a unique device link code")
}

// ConsumeLinkCode deletes an active code in the caller's transaction.
func (r *Repository) ConsumeLinkCode(ctx context.Context, code string) (string, error) {
	var issuer string
	err := r.db.QueryRow(ctx, `DELETE FROM device_link_codes WHERE code=$1 AND expires_at > now()
		RETURNING device_fingerprint`, code).Scan(&issuer)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrLinkCodeInvalid
	}
	return issuer, err
}

// CheckLink locks the devices through ResolveOwner and checks issuer eligibility.
// Its result says whether the devices already share an owner.
func CheckLink(ctx context.Context, tx pgx.Tx, issuer, joiner string, cutoff time.Time) (bool, error) {
	if issuer == joiner {
		return false, ErrLinkOwnCode
	}
	_, ownerErr := ResolveOwner(ctx, tx, []string{issuer, joiner})
	if ownerErr != nil && !errors.Is(ownerErr, ErrOwnerConflict) {
		return false, ownerErr
	}

	var sameOwner, otherOwner bool
	err := tx.QueryRow(ctx, `SELECT COALESCE(i.owner_id = j.owner_id, false),
		j.owner_id IS NOT NULL AND i.owner_id IS DISTINCT FROM j.owner_id
		FROM devices i LEFT JOIN devices j ON j.fingerprint = $2
		WHERE i.fingerprint = $1 AND NOT i.banned AND i.last_seen >= $3`,
		issuer, joiner, cutoff).Scan(&sameOwner, &otherOwner)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrLinkCodeInvalid
	}
	if err != nil {
		return false, err
	}
	if otherOwner {
		return false, ErrLinkAlreadyLinked
	}
	return sameOwner, ownerErr
}

type GroupDevice struct {
	Alias      *string `json:"alias"`
	ThisDevice bool    `json:"this_device"`
}

// GroupDevices reads the public device fields for the caller's group.
func (r *Repository) GroupDevices(ctx context.Context, fingerprint string) ([]GroupDevice, error) {
	rows, err := r.db.Query(ctx, `SELECT alias, fingerprint = $1 FROM devices
		WHERE fingerprint IN (`+GroupDevicesSQL("$1")+`)
		ORDER BY first_seen, fingerprint`, fingerprint)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[GroupDevice])
}
