package gooq

// locking.go implements the SELECT row-locking clause (FOR UPDATE / FOR SHARE,
// optionally SKIP LOCKED). The clause is recorded on the statement and rendered
// after LIMIT and OFFSET by the active dialect: PostgreSQL emits it, while
// SQLite omits it because it has no row-locking clause.

func (s *selectBuilder[R]) withLock(mode string, skipLocked bool) SelectLockStep[R] {
	cp := s.clone()
	if mode != "" {
		cp.stmt.lockMode = mode
	}
	if skipLocked {
		cp.stmt.skipLocked = true
	}
	return cp
}

func (s *selectBuilder[R]) ForUpdate() SelectLockStep[R]  { return s.withLock("FOR UPDATE", false) }
func (s *selectBuilder[R]) ForShare() SelectLockStep[R]   { return s.withLock("FOR SHARE", false) }
func (s *selectBuilder[R]) SkipLocked() SelectLockStep[R] { return s.withLock("", true) }
