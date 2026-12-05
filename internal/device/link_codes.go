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
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrLinkCodeInvalid   = errors.New("device link code is unavailable")
	ErrLinkOwnCode       = errors.New("cannot use a code on its issuing device")
	ErrLinkAlreadyLinked = errors.New("joining device belongs to another group")
	ErrLinkJoinerBanned  = errors.New("joining device is banned")
	linkCodeEncoding     = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)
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

// CheckLink locks the devices through ResolveOwner and checks link eligibility.
// Its result says whether the devices already share an owner.
func CheckLink(ctx context.Context, tx pgx.Tx, issuer, joiner string, cutoff time.Time) (bool, error) {
	if issuer == joiner {
		return false, ErrLinkOwnCode
	}
	_, ownerErr := ResolveOwner(ctx, tx, []string{issuer, joiner})
	if ownerErr != nil && !errors.Is(ownerErr, ErrOwnerConflict) {
		return false, ownerErr
	}

	var sameOwner, otherOwner, joinerBanned bool
	err := tx.QueryRow(ctx, `SELECT COALESCE(i.owner_id = j.owner_id, false),
		j.owner_id IS NOT NULL AND i.owner_id IS DISTINCT FROM j.owner_id,
		COALESCE(j.banned, false)
		FROM devices i LEFT JOIN devices j ON j.fingerprint = $2
		WHERE i.fingerprint = $1 AND NOT i.banned AND i.last_seen >= $3`,
		issuer, joiner, cutoff).Scan(&sameOwner, &otherOwner, &joinerBanned)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrLinkCodeInvalid
	}
	if err != nil {
		return false, err
	}
	if joinerBanned {
		return false, ErrLinkJoinerBanned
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

type LinkRenumbered struct {
	Boss       string
	ProfileKey string
	NewNumber  int64
	Duplicate  string
}

type RenumberFunc func(ctx context.Context, tx pgx.Tx, ownerID int64) ([]LinkRenumbered, error)

type LinkResult struct {
	Linked     bool
	Devices    []GroupDevice
	BossLoot   int
	Lab        int
	Renumbered []LinkRenumbered
}

type LinkRedeemer struct {
	pool     *pgxpool.Pool
	renumber RenumberFunc
}

func NewLinkRedeemer(pool *pgxpool.Pool, renumber RenumberFunc) *LinkRedeemer {
	return &LinkRedeemer{pool: pool, renumber: renumber}
}

// SQLState exposes the database error code without exposing its details.
func SQLState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func (r *LinkRedeemer) Redeem(ctx context.Context, code, joiner string, apply bool, cutoff time.Time) (LinkResult, error) {
	result, err := r.redeemOnce(ctx, code, joiner, apply, cutoff)
	if errors.Is(err, ErrOwnerChanged) || (apply && SQLState(err) == "40P01") {
		return r.redeemOnce(ctx, code, joiner, apply, cutoff)
	}
	return result, err
}

func (r *LinkRedeemer) redeemOnce(ctx context.Context, code, joiner string, apply bool, cutoff time.Time) (LinkResult, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return LinkResult{}, err
	}
	defer tx.Rollback(ctx)

	result, err := r.linkDevices(ctx, tx, code, joiner, cutoff)
	if err != nil {
		return LinkResult{}, err
	}
	if apply {
		result.Linked = true
		return result, tx.Commit(ctx)
	}
	return result, tx.Rollback(ctx)
}

func (r *LinkRedeemer) linkDevices(ctx context.Context, tx pgx.Tx, code, joiner string, cutoff time.Time) (LinkResult, error) {
	repo := NewRepository(tx)
	issuer, err := repo.ConsumeLinkCode(ctx, code)
	if err != nil {
		return LinkResult{}, err
	}
	linked, err := CheckLink(ctx, tx, issuer, joiner, cutoff)
	if err != nil {
		return LinkResult{}, err
	}

	result := LinkResult{Linked: linked}
	if !linked {
		ownerID, err := LinkOwner(ctx, tx, []string{issuer, joiner})
		if err != nil {
			return LinkResult{}, err
		}
		result.Renumbered, err = r.renumber(ctx, tx, ownerID)
		if err != nil {
			return LinkResult{}, err
		}
	}
	result.Devices, err = repo.GroupDevices(ctx, joiner)
	if err != nil {
		return LinkResult{}, err
	}
	err = tx.QueryRow(ctx, `WITH members AS (`+GroupDevicesSQL("$1")+`)
		SELECT (SELECT count(*) FROM boss_loot_runs WHERE device_id IN (SELECT * FROM members)),
		       (SELECT count(*) FROM lab_runs WHERE device_id IN (SELECT * FROM members))`, joiner).
		Scan(&result.BossLoot, &result.Lab)
	return result, err
}
