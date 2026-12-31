package postgres

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/menu/application"
	"restaurant-management-app/internal/menu/domain"
	platform "restaurant-management-app/internal/platform/postgres"
)

type Store struct{ pool *pgxpool.Pool }

var _ application.Store = (*Store)(nil)

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func databaseError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return domain.ErrConflict
		case "23503":
			return domain.ErrNotFound
		case "23514":
			return domain.ErrInvalidInput
		}
	}
	return domain.ErrUnavailable
}

func (s *Store) transaction(ctx context.Context, actor auth.Actor, now time.Time, rootOnly, write bool, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ErrUnavailable
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()
	if err := platform.AuthorizeActor(ctx, tx, actor, now, rootOnly, write); err != nil {
		if errors.Is(err, auth.ErrUnavailable) {
			return domain.ErrUnavailable
		}
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

func audit(ctx context.Context, tx pgx.Tx, actorID, action, entityType, entityID string, now time.Time) error {
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,entity_id,created_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, uuid.NewString(), actorID, action, entityType, entityID, now); err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

func readCategory(row pgx.Row) (domain.Category, error) {
	var c domain.Category
	if err := row.Scan(&c.ID, &c.Name, &c.Active, &c.Position, &c.CreatedAt); err != nil {
		return c, databaseError(err)
	}
	return c, nil
}

func (s *Store) CreateCategory(ctx context.Context, actor auth.Actor, name string, now time.Time) (domain.Category, error) {
	var category domain.Category
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		var err error
		category, err = insertCategory(ctx, tx, actor.UserID, name, now)
		return err
	})
	return category, err
}

// insertCategory adds the category at the end of the menu.
func insertCategory(ctx context.Context, tx pgx.Tx, actorID, name string, now time.Time) (domain.Category, error) {
	category, err := readCategory(tx.QueryRow(ctx, `INSERT INTO menu_categories (id,name,position,created_at)
		VALUES ($1,$2,(SELECT coalesce(max(position),0)+1 FROM menu_categories WHERE deleted_at IS NULL),$3)
		RETURNING id,name,active,position,created_at`, uuid.NewString(), name, now))
	if err != nil {
		return category, err
	}
	return category, audit(ctx, tx, actorID, "menu.category_created", "menu_category", category.ID, now)
}

// moveCategory puts the category at a place (from 1) and renumbers the menu without gaps.
// Menu writes are serialized by the root lock, so concurrent moves cannot interleave.
func moveCategory(ctx context.Context, tx pgx.Tx, id string, place int) (int, error) {
	rows, err := tx.Query(ctx, `SELECT id::text FROM menu_categories WHERE id<>$1 AND deleted_at IS NULL ORDER BY position,name COLLATE "C",id`, id)
	if err != nil {
		return 0, databaseError(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, databaseError(err)
	}
	place = min(place, len(ids)+1)
	ids = slices.Insert(ids, place-1, id)
	if _, err := tx.Exec(ctx, `UPDATE menu_categories c SET position=o.n
		FROM unnest($1::text[]) WITH ORDINALITY AS o(id,n) WHERE c.id=o.id::uuid AND c.position<>o.n`, ids); err != nil {
		return 0, databaseError(err)
	}
	return place, nil
}

func (s *Store) UpdateCategory(ctx context.Context, actor auth.Actor, id string, patch domain.CategoryPatch, now time.Time) (domain.Category, error) {
	var category domain.Category
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		current, err := readCategory(tx.QueryRow(ctx, "SELECT id,name,active,position,created_at FROM menu_categories WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id))
		if err != nil {
			return err
		}
		category = current
		if patch.Name != nil {
			category.Name = *patch.Name
		}
		if patch.Active != nil {
			category.Active = *patch.Active
		}
		if patch.Position != nil {
			if category.Position, err = moveCategory(ctx, tx, id, *patch.Position); err != nil {
				return err
			}
		}
		if category == current {
			return nil
		}
		if _, err := tx.Exec(ctx, "UPDATE menu_categories SET name=$1,active=$2 WHERE id=$3", category.Name, category.Active, id); err != nil {
			return databaseError(err)
		}
		return audit(ctx, tx, actor.UserID, "menu.category_updated", "menu_category", id, now)
	})
	return category, err
}

func (s *Store) DeleteCategory(ctx context.Context, actor auth.Actor, id string, items int, now time.Time) error {
	return s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		// Items before category: the same lock order as adding an item to a bill.
		rows, err := tx.Query(ctx, `UPDATE menu_items SET active=false,deleted_at=$1
			WHERE category_id=$2 AND deleted_at IS NULL RETURNING id::text`, now, id)
		if err != nil {
			return databaseError(err)
		}
		deleted, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return databaseError(err)
		}
		result, err := tx.Exec(ctx, "UPDATE menu_categories SET active=false,deleted_at=$1 WHERE id=$2 AND deleted_at IS NULL", now, id)
		if err != nil {
			return databaseError(err)
		}
		if result.RowsAffected() == 0 {
			return domain.ErrNotFound
		}
		if len(deleted) != items {
			return domain.ErrConflict
		}
		for _, itemID := range deleted {
			if err := audit(ctx, tx, actor.UserID, "menu.item_deleted", "menu_item", itemID, now); err != nil {
				return err
			}
		}
		return audit(ctx, tx, actor.UserID, "menu.category_deleted", "menu_category", id, now)
	})
}

func (s *Store) ListCategories(ctx context.Context, actor auth.Actor, filter domain.Filter, now time.Time) (domain.CategoryPage, error) {
	page := domain.CategoryPage{Items: []domain.Category{}, Limit: filter.Limit, Offset: filter.Offset}
	err := s.transaction(ctx, actor, now, filter.Administrative(), false, func(tx pgx.Tx) error {
		// Count and page use one statement/snapshot, including an empty far page.
		rows, err := tx.Query(ctx, `WITH filtered AS MATERIALIZED (
			SELECT id,name,active,position,created_at FROM menu_categories
			WHERE deleted_at IS NULL AND ($1='all' OR ($1='true' AND active) OR ($1='false' AND NOT active))
		), page AS (
			SELECT * FROM filtered ORDER BY position,name COLLATE "C",id LIMIT $2 OFFSET $3
		) SELECT totals.total,p.id,p.name,p.active,p.position,p.created_at
		FROM (SELECT count(*) AS total FROM filtered) totals LEFT JOIN page p ON true
		ORDER BY p.position,p.name COLLATE "C",p.id`, filter.Active, filter.Limit, filter.Offset)
		if err != nil {
			return databaseError(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, name *string
			var active *bool
			var position *int
			var created *time.Time
			if err := rows.Scan(&page.Total, &id, &name, &active, &position, &created); err != nil {
				return domain.ErrUnavailable
			}
			if id != nil {
				page.Items = append(page.Items, domain.Category{ID: *id, Name: *name, Active: *active, Position: *position, CreatedAt: *created})
			}
		}
		if rows.Err() != nil {
			return domain.ErrUnavailable
		}
		return nil
	})
	return page, err
}

const itemSelect = `SELECT i.id,i.menu_number,i.name,i.price_cents,i.sizes,i.currency,i.active,i.created_at,
	c.id,c.name,c.active,c.position,c.created_at FROM menu_items i JOIN menu_categories c ON c.id=i.category_id WHERE i.deleted_at IS NULL AND `

func readItem(row pgx.Row) (domain.Item, error) {
	var item domain.Item
	if err := row.Scan(&item.ID, &item.MenuNumber, &item.Name, &item.PriceCents, &item.Sizes, &item.Currency,
		&item.Active, &item.CreatedAt, &item.Category.ID, &item.Category.Name, &item.Category.Active, &item.Category.Position, &item.Category.CreatedAt); err != nil {
		return item, databaseError(err)
	}
	return item, nil
}

func (s *Store) CreateItem(ctx context.Context, actor auth.Actor, input domain.NewItem, now time.Time) (domain.Item, error) {
	var item domain.Item
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		category, err := readCategory(tx.QueryRow(ctx, "SELECT id,name,active,position,created_at FROM menu_categories WHERE id=$1 AND deleted_at IS NULL FOR SHARE", input.CategoryID))
		if err != nil {
			return err
		}
		if !category.Active {
			return domain.ErrConflict
		}
		id, err := insertItem(ctx, tx, actor.UserID, input, now)
		if err != nil {
			return err
		}
		item, err = readItem(tx.QueryRow(ctx, itemSelect+"i.id=$1", id))
		return err
	})
	return item, err
}

func insertItem(ctx context.Context, tx pgx.Tx, actorID string, input domain.NewItem, now time.Time) (string, error) {
	id := uuid.NewString()
	if _, err := tx.Exec(ctx, `INSERT INTO menu_items (id,category_id,menu_number,name,price_cents,sizes,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, input.CategoryID, input.MenuNumber, input.Name, input.PriceCents, input.Sizes, now); err != nil {
		return "", databaseError(err)
	}
	return id, audit(ctx, tx, actorID, "menu.item_created", "menu_item", id, now)
}

func saveItem(ctx context.Context, tx pgx.Tx, actorID string, item domain.Item, now time.Time) error {
	if _, err := tx.Exec(ctx, `UPDATE menu_items SET category_id=$1,name=$2,price_cents=$3,sizes=$4,active=$5 WHERE id=$6`,
		item.Category.ID, item.Name, item.PriceCents, item.Sizes, item.Active, item.ID); err != nil {
		return databaseError(err)
	}
	return audit(ctx, tx, actorID, "menu.item_updated", "menu_item", item.ID, now)
}

// Import matches categories by name (ignoring case) and items by number. An
// existing item keeps its active flag; nothing is ever removed.
func (s *Store) Import(ctx context.Context, actor auth.Actor, input []domain.ImportCategory, now time.Time) (domain.ImportResult, error) {
	var result domain.ImportResult
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,name,active,position,created_at FROM menu_categories
			WHERE deleted_at IS NULL ORDER BY active DESC,position,name COLLATE "C",id FOR SHARE`)
		if err != nil {
			return databaseError(err)
		}
		known, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Category, error) { return readCategory(row) })
		if err != nil {
			return err
		}
		for _, group := range input {
			at := slices.IndexFunc(known, func(c domain.Category) bool { return strings.EqualFold(c.Name, group.Name) })
			if at < 0 {
				category, err := insertCategory(ctx, tx, actor.UserID, group.Name, now)
				if err != nil {
					return err
				}
				at, known = len(known), append(known, category)
				result.CategoriesCreated++
			}
			category := known[at]
			if !category.Active {
				return domain.ErrConflict
			}
			for _, entry := range group.Items {
				current, err := readItem(tx.QueryRow(ctx, itemSelect+"i.menu_number=$1 FOR UPDATE OF i", entry.MenuNumber))
				if errors.Is(err, domain.ErrNotFound) {
					entry.CategoryID = category.ID
					if _, err := insertItem(ctx, tx, actor.UserID, entry, now); err != nil {
						return err
					}
					result.Created++
					continue
				}
				if err != nil {
					return err
				}
				item := current
				item.Name, item.PriceCents, item.Sizes, item.Category = entry.Name, entry.PriceCents, entry.Sizes, category
				if item.Category.ID == current.Category.ID && item.Name == current.Name &&
					item.PriceCents == current.PriceCents && slices.Equal(item.Sizes, current.Sizes) {
					result.Unchanged++
					continue
				}
				if err := saveItem(ctx, tx, actor.UserID, item, now); err != nil {
					return err
				}
				result.Updated++
			}
		}
		return nil
	})
	if err != nil {
		return domain.ImportResult{}, err
	}
	return result, nil
}

func (s *Store) UpdateItem(ctx context.Context, actor auth.Actor, id string, patch domain.ItemPatch, now time.Time) (domain.Item, error) {
	var item domain.Item
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		current, err := readItem(tx.QueryRow(ctx, itemSelect+"i.id=$1 FOR UPDATE OF i", id))
		if err != nil {
			return err
		}
		item = current
		if patch.Name != nil {
			item.Name = *patch.Name
		}
		if patch.Sizes != nil {
			item.Sizes = *patch.Sizes
			if len(item.Sizes) > 0 {
				item.PriceCents = domain.LowestPrice(item.Sizes)
			}
		}
		if patch.PriceCents != nil {
			if len(item.Sizes) > 0 {
				return domain.ErrInvalidInput
			}
			item.PriceCents = *patch.PriceCents
		}
		if patch.Active != nil {
			item.Active = *patch.Active
		}
		if patch.CategoryID != nil || (patch.Active != nil && *patch.Active) {
			categoryID := item.Category.ID
			if patch.CategoryID != nil {
				categoryID = *patch.CategoryID
			}
			item.Category, err = readCategory(tx.QueryRow(ctx,
				"SELECT id,name,active,position,created_at FROM menu_categories WHERE id=$1 AND deleted_at IS NULL FOR SHARE", categoryID))
			if err != nil {
				return err
			}
			if item.Active && !item.Category.Active {
				return domain.ErrConflict
			}
		}
		if reflect.DeepEqual(item, current) {
			return nil
		}
		return saveItem(ctx, tx, actor.UserID, item, now)
	})
	return item, err
}

func (s *Store) DeleteItem(ctx context.Context, actor auth.Actor, id string, now time.Time) error {
	return s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, "UPDATE menu_items SET active=false,deleted_at=$1 WHERE id=$2 AND deleted_at IS NULL", now, id)
		if err != nil {
			return databaseError(err)
		}
		if result.RowsAffected() == 0 {
			return domain.ErrNotFound
		}
		return audit(ctx, tx, actor.UserID, "menu.item_deleted", "menu_item", id, now)
	})
}

func (s *Store) ListItems(ctx context.Context, actor auth.Actor, filter domain.Filter, now time.Time) (domain.ItemPage, error) {
	page := domain.ItemPage{Items: []domain.Item{}, Limit: filter.Limit, Offset: filter.Offset}
	err := s.transaction(ctx, actor, now, filter.Administrative(), false, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH filtered AS MATERIALIZED (
			SELECT i.id,i.menu_number,i.name,i.price_cents,i.sizes,i.currency,i.active,i.created_at,
			c.id AS category_id,c.name AS category_name,c.active AS category_active,c.position AS category_position,c.created_at AS category_created_at,
			CASE WHEN i.menu_number=upper($2) THEN 0 ELSE 1 END AS rank
			FROM menu_items i JOIN menu_categories c ON c.id=i.category_id
			WHERE i.deleted_at IS NULL AND ($1='all' OR ($1='true' AND i.active AND c.active) OR ($1='false' AND NOT i.active))
			AND ($2='' OR i.menu_number=upper($2) OR strpos(lower(i.name),lower($2))>0)
			AND ($3='' OR i.menu_number=$3) AND ($4='' OR i.category_id::text=$4)
		), sorted AS (
			-- Menu order: category, then numbers as people count them (2 before 10, D2 before D10).
			SELECT *,row_number() OVER (ORDER BY rank,category_position,category_name COLLATE "C",category_id,
				substring(menu_number from '^[0-9]+')::bigint NULLS LAST,
				substring(menu_number from '^[A-Z]+') NULLS FIRST,
				substring(menu_number from '^[A-Z]+([0-9]+)')::bigint NULLS FIRST,menu_number,id) AS place
			FROM filtered
		), page AS (
			SELECT * FROM sorted ORDER BY place LIMIT $5 OFFSET $6
		) SELECT totals.total,p.id,p.menu_number,p.name,p.price_cents,p.sizes,p.currency,p.active,p.created_at,
			p.category_id,p.category_name,p.category_active,p.category_position,p.category_created_at
		FROM (SELECT count(*) AS total FROM filtered) totals LEFT JOIN page p ON true
		ORDER BY p.place`,
			filter.Active, filter.Query, filter.Number, filter.CategoryID, filter.Limit, filter.Offset)
		if err != nil {
			return databaseError(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, number, name, currency, categoryID, categoryName *string
			var price *int64
			var sizes []domain.Size
			var categoryPosition *int
			var active, categoryActive *bool
			var created, categoryCreated *time.Time
			if err := rows.Scan(&page.Total, &id, &number, &name, &price, &sizes, &currency, &active, &created,
				&categoryID, &categoryName, &categoryActive, &categoryPosition, &categoryCreated); err != nil {
				return domain.ErrUnavailable
			}
			if id != nil {
				page.Items = append(page.Items, domain.Item{
					ID: *id, MenuNumber: *number, Name: *name, PriceCents: *price, Sizes: sizes,
					Currency: *currency, Active: *active, CreatedAt: *created,
					Category: domain.Category{ID: *categoryID, Name: *categoryName, Active: *categoryActive, Position: *categoryPosition, CreatedAt: *categoryCreated},
				})
			}
		}
		if rows.Err() != nil {
			return domain.ErrUnavailable
		}
		return nil
	})
	return page, err
}
