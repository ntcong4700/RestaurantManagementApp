package postgres

import (
	"context"
	"errors"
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
	if err := row.Scan(&c.ID, &c.Name, &c.Active, &c.CreatedAt); err != nil {
		return c, databaseError(err)
	}
	return c, nil
}

func (s *Store) CreateCategory(ctx context.Context, actor auth.Actor, name string, now time.Time) (domain.Category, error) {
	var category domain.Category
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		var err error
		category, err = readCategory(tx.QueryRow(ctx, `INSERT INTO menu_categories (id,name,created_at)
			VALUES ($1,$2,$3) RETURNING id,name,active,created_at`, uuid.NewString(), name, now))
		if err != nil {
			return err
		}
		return audit(ctx, tx, actor.UserID, "menu.category_created", "menu_category", category.ID, now)
	})
	return category, err
}

func (s *Store) UpdateCategory(ctx context.Context, actor auth.Actor, id string, patch domain.CategoryPatch, now time.Time) (domain.Category, error) {
	var category domain.Category
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		current, err := readCategory(tx.QueryRow(ctx, "SELECT id,name,active,created_at FROM menu_categories WHERE id=$1 FOR UPDATE", id))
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

func (s *Store) ListCategories(ctx context.Context, actor auth.Actor, filter domain.Filter, now time.Time) (domain.CategoryPage, error) {
	page := domain.CategoryPage{Items: []domain.Category{}, Limit: filter.Limit, Offset: filter.Offset}
	err := s.transaction(ctx, actor, now, filter.Administrative(), false, func(tx pgx.Tx) error {
		// Count and page use one statement/snapshot, including an empty far page.
		rows, err := tx.Query(ctx, `WITH filtered AS MATERIALIZED (
			SELECT id,name,active,created_at FROM menu_categories
			WHERE $1='all' OR ($1='true' AND active) OR ($1='false' AND NOT active)
		), page AS (
			SELECT * FROM filtered ORDER BY name COLLATE "C",id LIMIT $2 OFFSET $3
		) SELECT totals.total,p.id,p.name,p.active,p.created_at
		FROM (SELECT count(*) AS total FROM filtered) totals LEFT JOIN page p ON true
		ORDER BY p.name COLLATE "C",p.id`, filter.Active, filter.Limit, filter.Offset)
		if err != nil {
			return databaseError(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, name *string
			var active *bool
			var created *time.Time
			if err := rows.Scan(&page.Total, &id, &name, &active, &created); err != nil {
				return domain.ErrUnavailable
			}
			if id != nil {
				page.Items = append(page.Items, domain.Category{ID: *id, Name: *name, Active: *active, CreatedAt: *created})
			}
		}
		if rows.Err() != nil {
			return domain.ErrUnavailable
		}
		return nil
	})
	return page, err
}

const itemSelect = `SELECT i.id,i.menu_number,i.name,i.price_cents,i.currency,i.active,i.created_at,
	c.id,c.name,c.active,c.created_at FROM menu_items i JOIN menu_categories c ON c.id=i.category_id WHERE i.id=$1`

func readItem(row pgx.Row) (domain.Item, error) {
	var item domain.Item
	if err := row.Scan(&item.ID, &item.MenuNumber, &item.Name, &item.PriceCents, &item.Currency,
		&item.Active, &item.CreatedAt, &item.Category.ID, &item.Category.Name, &item.Category.Active, &item.Category.CreatedAt); err != nil {
		return item, databaseError(err)
	}
	return item, nil
}

func (s *Store) CreateItem(ctx context.Context, actor auth.Actor, input domain.NewItem, now time.Time) (domain.Item, error) {
	var item domain.Item
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		category, err := readCategory(tx.QueryRow(ctx, "SELECT id,name,active,created_at FROM menu_categories WHERE id=$1 FOR SHARE", input.CategoryID))
		if err != nil {
			return err
		}
		if !category.Active {
			return domain.ErrConflict
		}
		id := uuid.NewString()
		if _, err := tx.Exec(ctx, `INSERT INTO menu_items (id,category_id,menu_number,name,price_cents,created_at)
			VALUES ($1,$2,$3,$4,$5,$6)`, id, category.ID, input.MenuNumber, input.Name, input.PriceCents, now); err != nil {
			return databaseError(err)
		}
		item, err = readItem(tx.QueryRow(ctx, itemSelect, id))
		if err != nil {
			return err
		}
		return audit(ctx, tx, actor.UserID, "menu.item_created", "menu_item", id, now)
	})
	return item, err
}

func (s *Store) UpdateItem(ctx context.Context, actor auth.Actor, id string, patch domain.ItemPatch, now time.Time) (domain.Item, error) {
	var item domain.Item
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		current, err := readItem(tx.QueryRow(ctx, itemSelect+" FOR UPDATE OF i", id))
		if err != nil {
			return err
		}
		item = current
		if patch.Name != nil {
			item.Name = *patch.Name
		}
		if patch.PriceCents != nil {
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
				"SELECT id,name,active,created_at FROM menu_categories WHERE id=$1 FOR SHARE", categoryID))
			if err != nil {
				return err
			}
			if item.Active && !item.Category.Active {
				return domain.ErrConflict
			}
		}
		if item == current {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE menu_items SET category_id=$1,name=$2,price_cents=$3,active=$4 WHERE id=$5`,
			item.Category.ID, item.Name, item.PriceCents, item.Active, id); err != nil {
			return databaseError(err)
		}
		return audit(ctx, tx, actor.UserID, "menu.item_updated", "menu_item", id, now)
	})
	return item, err
}

func (s *Store) ListItems(ctx context.Context, actor auth.Actor, filter domain.Filter, now time.Time) (domain.ItemPage, error) {
	page := domain.ItemPage{Items: []domain.Item{}, Limit: filter.Limit, Offset: filter.Offset}
	err := s.transaction(ctx, actor, now, filter.Administrative(), false, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH filtered AS MATERIALIZED (
			SELECT i.id,i.menu_number,i.name,i.price_cents,i.currency,i.active,i.created_at,
			c.id AS category_id,c.name AS category_name,c.active AS category_active,c.created_at AS category_created_at,
			CASE WHEN i.menu_number=upper($2) THEN 0 ELSE 1 END AS rank
			FROM menu_items i JOIN menu_categories c ON c.id=i.category_id
			WHERE ($1='all' OR ($1='true' AND i.active AND c.active) OR ($1='false' AND NOT i.active))
			AND ($2='' OR i.menu_number=upper($2) OR strpos(lower(i.name),lower($2))>0)
			AND ($3='' OR i.menu_number=$3) AND ($4='' OR i.category_id::text=$4)
		), page AS (
			SELECT * FROM filtered ORDER BY rank,menu_number,id LIMIT $5 OFFSET $6
		) SELECT totals.total,p.id,p.menu_number,p.name,p.price_cents,p.currency,p.active,p.created_at,
			p.category_id,p.category_name,p.category_active,p.category_created_at
		FROM (SELECT count(*) AS total FROM filtered) totals LEFT JOIN page p ON true
		ORDER BY p.rank,p.menu_number,p.id`,
			filter.Active, filter.Query, filter.Number, filter.CategoryID, filter.Limit, filter.Offset)
		if err != nil {
			return databaseError(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, number, name, currency, categoryID, categoryName *string
			var price *int64
			var active, categoryActive *bool
			var created, categoryCreated *time.Time
			if err := rows.Scan(&page.Total, &id, &number, &name, &price, &currency, &active, &created,
				&categoryID, &categoryName, &categoryActive, &categoryCreated); err != nil {
				return domain.ErrUnavailable
			}
			if id != nil {
				page.Items = append(page.Items, domain.Item{
					ID: *id, MenuNumber: *number, Name: *name, PriceCents: *price,
					Currency: *currency, Active: *active, CreatedAt: *created,
					Category: domain.Category{ID: *categoryID, Name: *categoryName, Active: *categoryActive, CreatedAt: *categoryCreated},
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
