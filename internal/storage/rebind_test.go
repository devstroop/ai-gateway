package storage

import "testing"

func TestRebindPostgres(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"SELECT * FROM t WHERE a = ? AND b = ?", "SELECT * FROM t WHERE a = $1 AND b = $2"},
		{"INSERT INTO t (a, b) VALUES (?, ?)", "INSERT INTO t (a, b) VALUES ($1, $2)"},
		{"SELECT '?' FROM t WHERE x = ?", "SELECT '?' FROM t WHERE x = $1"},
		{"SELECT * FROM t", "SELECT * FROM t"},
		{"SELECT \"?\" FROM t WHERE x = ?", "SELECT \"?\" FROM t WHERE x = $1"},
		{"SELECT 1 -- ?\nWHERE x = ?", "SELECT 1 -- ?\nWHERE x = $1"},
		{"SELECT /* ? */ 1 WHERE x = ?", "SELECT /* ? */ 1 WHERE x = $1"},
	}
	for _, c := range cases {
		got := rebindPostgres(c.in)
		if got != c.want {
			t.Errorf("rebind(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
