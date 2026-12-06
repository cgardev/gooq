package gooq

import (
	"context"
	"errors"
	"testing"
)

func TestSetOperationsAllAndTailClauses(t *testing.T) {
	users := NewTable("users")
	admins := NewTable("admins")
	userID := NewField[int64](users, "id")
	adminID := NewField[int64](admins, "id")
	idCol := Raw[int64]("id")

	left := Select1(userID).From(users)
	right := Select1(adminID).From(admins)

	t.Run("intersect all and except all", func(t *testing.T) {
		cases := []struct {
			name   string
			query  SelectQuery[Record1[int64]]
			wantPG string
		}{
			{
				name:   "intersect all",
				query:  left.IntersectAll(right),
				wantPG: `SELECT "users"."id" FROM "users" INTERSECT ALL SELECT "admins"."id" FROM "admins"`,
			},
			{
				name:   "except all",
				query:  left.ExceptAll(right),
				wantPG: `SELECT "users"."id" FROM "users" EXCEPT ALL SELECT "admins"."id" FROM "admins"`,
			},
		}
		for _, tc := range cases {
			got, _, err := tc.query.SQLFor(Postgres())
			if err != nil {
				t.Fatalf("%s postgres err: %v", tc.name, err)
			}
			if got != tc.wantPG {
				t.Errorf("%s postgres = %q, want %q", tc.name, got, tc.wantPG)
			}
			if _, _, err := tc.query.SQLFor(SQLite()); !errors.Is(err, ErrSetOpUnsupported) {
				t.Errorf("%s sqlite err = %v, want ErrSetOpUnsupported", tc.name, err)
			}
		}
	})

	t.Run("compound order by unqualified and limit offset", func(t *testing.T) {
		base := left.UnionAll(right)
		term := userID.Desc()
		withTail := base.OrderBy(term).Limit(10).Offset(2)
		// Mutating term via NullsLast must NOT mutate withTail.
		_ = term.NullsLast()

		gotPG, _, err := withTail.SQLFor(Postgres())
		if err != nil {
			t.Fatalf("postgres err: %v", err)
		}
		wantPG := `SELECT "users"."id" FROM "users" UNION ALL SELECT "admins"."id" FROM "admins" ORDER BY "id" DESC LIMIT 10 OFFSET 2`
		if gotPG != wantPG {
			t.Errorf("postgres = %q, want %q", gotPG, wantPG)
		}

		gotSQLite, _, err := withTail.SQLFor(SQLite())
		if err != nil {
			t.Fatalf("sqlite err: %v", err)
		}
		if gotSQLite != wantPG {
			t.Errorf("sqlite = %q, want %q", gotSQLite, wantPG)
		}

		// Copy-on-write: base remains untouched.
		baseSQL, _, err := base.SQLFor(Postgres())
		if err != nil {
			t.Fatalf("base err: %v", err)
		}
		wantBase := `SELECT "users"."id" FROM "users" UNION ALL SELECT "admins"."id" FROM "admins"`
		if baseSQL != wantBase {
			t.Errorf("base mutated to %q, want %q", baseSQL, wantBase)
		}
		_ = idCol
	})

	t.Run("nil order/group operand", func(t *testing.T) {
		if _, _, err := left.GroupBy(nil).SQL(); !errors.Is(err, ErrNilOperand) {
			t.Errorf("GroupBy(nil) err = %v, want ErrNilOperand", err)
		}
		if _, _, err := left.OrderBy(nil).SQL(); !errors.Is(err, ErrNilOperand) {
			t.Errorf("OrderBy(nil) err = %v, want ErrNilOperand", err)
		}
		if _, _, err := left.Union(right).OrderBy(nil).SQL(); !errors.Is(err, ErrNilOperand) {
			t.Errorf("Union().OrderBy(nil) err = %v, want ErrNilOperand", err)
		}
	})
}

func TestSelectStepZeroValueAndNilGuards(t *testing.T) {
	var (
		zeroFrom  SelectFromStep[Record1[int64]]
		zeroJoin  SelectJoinStep[Record1[int64]]
		zeroOn    SelectOnStep[Record1[int64]]
		zeroWhere SelectWhereStep[Record1[int64]]
		zeroCond  SelectConditionStep[Record1[int64]]
		zeroGroup SelectGroupByStep[Record1[int64]]
		zeroHave  SelectHavingStep[Record1[int64]]
		zeroOrder SelectOrderByStep[Record1[int64]]
		zeroLimit SelectLimitStep[Record1[int64]]
		zeroLock  SelectLockStep[Record1[int64]]
		zeroFinal SelectFinalStep[Record1[int64]]
	)

	stmts := []Statement{
		zeroFrom, zeroFrom.Distinct(), zeroFrom.From(Book),
		zeroJoin, zeroJoin.Join(Author).On(True()),
		zeroOn.On(True()),
		zeroWhere, zeroWhere.Where(True()),
		zeroCond, zeroCond.And(True()),
		zeroGroup, zeroGroup.GroupBy(Book.ID),
		zeroHave, zeroHave.Having(True()),
		zeroOrder, zeroOrder.OrderBy(Book.ID.Asc()),
		zeroLimit, zeroLimit.Limit(5), zeroLimit.Offset(1),
		zeroLock, zeroLock.ForUpdate(), zeroLock.ForShare(), zeroLock.SkipLocked(),
		zeroFinal, zeroFinal.Using(nil),
		Select1(Book.ID).From(Book).Union(nil),
		Select1(Book.ID).From(Book).Union(zeroFinal),
		Select1(Book.ID).From(Book).Where(Exists(nil)),
		Select1(Book.ID).From(Book).Where(Book.ID.InSubquery(nil)),
		Select1(ScalarSubquery[int64](nil)).From(Book),
	}

	for i, s := range stmts {
		if _, _, err := s.SQL(); !errors.Is(err, ErrNilOperand) {
			t.Errorf("case %d: SQL() err = %v, want ErrNilOperand", i, err)
		}
	}

	if _, err := FetchInto[struct{}](context.Background(), nil, nil); !errors.Is(err, ErrNilOperand) {
		t.Errorf("FetchInto(nil) err = %v, want ErrNilOperand", err)
	}
	if _, err := FetchOneInto[struct{}](context.Background(), nil, nil); !errors.Is(err, ErrNilOperand) {
		t.Errorf("FetchOneInto(nil) err = %v, want ErrNilOperand", err)
	}
	if _, err := FetchMap[int64, struct{}](context.Background(), nil, nil, "id"); !errors.Is(err, ErrNilOperand) {
		t.Errorf("FetchMap(nil) err = %v, want ErrNilOperand", err)
	}
	if _, err := BatchExec(context.Background(), &batchRecordingDB{}, nil); !errors.Is(err, ErrNilOperand) {
		t.Errorf("BatchExec(nil step) err = %v, want ErrNilOperand", err)
	}
	if _, err := BatchExec(context.Background(), nil); !errors.Is(err, ErrNilDB) {
		t.Errorf("BatchExec(nil db) err = %v, want ErrNilDB", err)
	}
}
