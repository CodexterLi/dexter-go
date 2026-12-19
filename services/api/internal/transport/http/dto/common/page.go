package common

// PageRequest is the pagination request.
type PageRequest struct {
	Page     int `form:"page" binding:"omitempty,min=1"`      // Page number, starting from 1
	PageSize int `form:"page_size" binding:"omitempty,min=1"` // Items per page
}

// DefaultPage applies default pagination parameters.
func (p *PageRequest) DefaultPage() {
	if p.Page <= 0 {
		p.Page = 1
	}
	if p.PageSize <= 0 {
		p.PageSize = 20
	}
}

// Offset computes the pagination offset.
func (p *PageRequest) Offset() int {
	return (p.Page - 1) * p.PageSize
}

// PageResponse is the paginated response.
type PageResponse[T any] struct {
	List     []T   `json:"list"`      // Data list
	Total    int64 `json:"total"`     // Total count
	Page     int   `json:"page"`      // Current page
	PageSize int   `json:"page_size"` // Items per page
}

// NewPageResponse creates a paginated response. A nil list becomes an empty
// one, so a page without data is sent as [] rather than null.
func NewPageResponse[T any](list []T, total int64, page, pageSize int) *PageResponse[T] {
	if list == nil {
		list = []T{}
	}
	return &PageResponse[T]{
		List:     list,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}
}
