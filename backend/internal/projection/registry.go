package projection

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/anby/wiki/backend/internal/search"
)

// NewPageRegistry registers every page projection in rebuild order.
func NewPageRegistry(pool *pgxpool.Pool, logger *slog.Logger, backend search.SearchAdapter) (*Registry, *SearchBuilder) {
	reg := NewRegistry()
	reg.Register(NewPageLinksBuilder(pool))
	reg.Register(NewOutlineBuilder(pool))
	reg.Register(NewExternalLinksBuilder(pool, logger))
	reg.Register(NewEntityMentionsBuilder(pool))
	reg.Register(NewComponentDependencyBuilder(pool))
	reg.Register(NewClaimUsageBuilder(pool))
	reg.Register(NewCitationUsageBuilder(pool))
	reg.Register(NewRelatedPagesBuilder(pool))
	reg.Register(NewRenderedPageBuilder(pool))
	reg.Register(NewRenderedSectionsBuilder(pool))
	searchBuilder := NewSearchBuilder(pool, backend)
	reg.Register(searchBuilder)
	return reg, searchBuilder
}
