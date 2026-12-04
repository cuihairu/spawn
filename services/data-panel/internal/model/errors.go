package model

import "errors"

// Sentinel error: HTTP status mapping is handled uniformly by httperr.ErrorHandler,
// the logic/model layers only return the semantics (the same split of duties as the
// community service).
var ErrStatNotFound = errors.New("stat not found")
