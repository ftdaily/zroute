package connections

import "context"

func (s PGStore) Active(ctx context.Context, provider string) ([]Connection, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+columns+" FROM provider_connections WHERE status='active' AND (oauth_expires_at IS NULL OR oauth_expires_at>now()) AND ($1='' OR provider_id=$1) ORDER BY priority,id", provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, e := scan(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
