package gooq

func (s *selectBuilder[R]) withLock(mode string, skipLocked bool) *selectBuilder[R] {
	cp := s.clone()
	if cp.setOp != nil {
		if mode != "" {
			cp.setOp.lockMode = mode
		}
		if skipLocked {
			cp.setOp.skipLocked = true
		}
		return cp
	}
	if mode != "" {
		cp.stmt.lockMode = mode
	}
	if skipLocked {
		cp.stmt.skipLocked = true
	}
	return cp
}

// ForUpdate adds a FOR UPDATE locking clause to the query.
func (s SelectLockStep[R]) ForUpdate() SelectLockStep[R] {
	return wrapLock(s.builder().withLock("FOR UPDATE", false))
}

// ForShare adds a FOR SHARE locking clause to the query.
func (s SelectLockStep[R]) ForShare() SelectLockStep[R] {
	return wrapLock(s.builder().withLock("FOR SHARE", false))
}

// SkipLocked appends SKIP LOCKED to the locking clause.
func (s SelectLockStep[R]) SkipLocked() SelectLockStep[R] {
	return wrapLock(s.builder().withLock("", true))
}
