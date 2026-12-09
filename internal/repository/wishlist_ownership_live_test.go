// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 FireBall1725 (Adaléa)

package repository

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A book on a wishlist is a book nobody holds, so it can only reach the
// ownership scope through the caller's own row. Two things used to stop it:
// the arm read `wishlist_items`, a table migration 000025 replaced and nothing
// writes any more, and the ownership facet was counted with the library filter
// applied, which a wishlist book can never satisfy.
//
// Either one is enough to make the wishlist facet read zero while `/me/books`
// happily returns the same books, which is what a reader sees as an empty
// "Wishlist" beside a full grid.
//
// These tests build their own fixture rather than reading the restored
// collection: the state under test is "wished, not held", which a real library
// may or may not happen to contain.

func wishlistFixture(t *testing.T, pool *pgxpool.Pool, ctx context.Context) (user, library, book uuid.UUID) {
	t.Helper()
	user = scratchUser(t, pool, ctx)

	library = uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO libraries (id, name, owner_id, slug) VALUES ($1, 'Scratch library', $2, $3)`,
		library, user, "scratch-"+library.String()[:8]); err != nil {
		t.Fatalf("creating a library: %v", err)
	}

	// The catalogue ships media types with the migrations; borrowing one keeps
	// this fixture from depending on which of them exist.
	var mediaType uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM media_types LIMIT 1`).Scan(&mediaType); err != nil {
		t.Fatalf("no media type to attach a book to: %v", err)
	}

	book = uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO books (id, media_type_id, title) VALUES ($1, $2, 'A book nobody holds')`,
		book, mediaType); err != nil {
		t.Fatalf("creating a book: %v", err)
	}

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM books WHERE id = $1`, book)
		_, _ = pool.Exec(ctx, `DELETE FROM libraries WHERE id = $1`, library)
	})
	return user, library, book
}

func wish(t *testing.T, pool *pgxpool.Pool, ctx context.Context, user, book uuid.UUID) {
	t.Helper()
	// The book is in no library, which is the whole point: only the personal
	// arm of the scope can produce it.
	if _, err := pool.Exec(ctx,
		`INSERT INTO wishlist (user_id, book_id) VALUES ($1, $2)`, user, book); err != nil {
		t.Fatalf("wishing a book: %v", err)
	}
}

func TestWishlistedBookIsOwnedAsWishlist(t *testing.T) {
	pool, ctx := tiersPool(t)
	user, _, book := wishlistFixture(t, pool, ctx)
	wish(t, pool, ctx, user, book)

	// $1 is the readable library set and $2 the caller, per bookScopeCTE's
	// contract; nothing is readable here, so the shelf arm contributes nothing.
	var ownership string
	err := pool.QueryRow(ctx,
		`SELECT o.ownership FROM (`+bookScopeCTE(1, 2)+`) o WHERE o.book_id = $3`,
		[]uuid.UUID{}, user, book).Scan(&ownership)
	if err != nil {
		t.Fatalf("the ownership scope produced no row for a wished book: %v", err)
	}
	if ownership != OwnershipWishlist {
		t.Fatalf("ownership = %q, want %q", ownership, OwnershipWishlist)
	}
}

func TestOwnershipFacetCountsWishlistWhileALibraryIsFiltered(t *testing.T) {
	pool, ctx := tiersPool(t)
	books := NewBookRepo(pool)
	user, library, book := wishlistFixture(t, pool, ctx)
	wish(t, pool, ctx, user, book)

	// Both shipped clients send `lib=` on their own, so the facet has to keep
	// counting ownership while a library is selected.
	facets, err := books.Facets(ctx, []uuid.UUID{library},
		FacetSelection{Libraries: []uuid.UUID{library}}, "", nil, user)
	if err != nil {
		t.Fatalf("counting facets: %v", err)
	}

	for _, v := range facets.Ownership {
		if v.Value != OwnershipWishlist {
			continue
		}
		if v.Count != 1 {
			t.Fatalf("wishlist facet = %d with a library filter and one wished book, want 1", v.Count)
		}
		return
	}
	t.Fatalf("the ownership facet has no %q dimension: %+v", OwnershipWishlist, facets.Ownership)
}
