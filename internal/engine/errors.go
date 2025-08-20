package engine

import "fmt"

// Error codes are the MongoDB wire protocol codes Lithos returns.
const (
	CodeInternal              = 1
	CodeBadValue              = 2
	CodeFailedToParse         = 9
	CodeNamespaceNotFound     = 26
	CodeIndexNotFound         = 27
	CodePathNotViable         = 28
	CodeCursorNotFound        = 43
	CodeNamespaceExists       = 48
	CodeCommandNotFound       = 59
	CodeImmutableField        = 66
	CodeCannotIndexParallel   = 67
	CodeIndexOptionsConflict  = 85
	CodeIndexKeySpecsConflict = 86
	CodeDuplicateKey          = 11000
	CodeProjectionMixed       = 31254
	CodeUnknownField          = 40415
	CodeInvalidNamespace      = 73
	CodeOperationFailed       = 96
	CodeWriteConflict         = 112
)

var codeNames = map[int]string{
	CodeInternal:              "InternalError",
	CodeBadValue:              "BadValue",
	CodeFailedToParse:         "FailedToParse",
	CodeNamespaceNotFound:     "NamespaceNotFound",
	CodeIndexNotFound:         "IndexNotFound",
	CodePathNotViable:         "PathNotViable",
	CodeCursorNotFound:        "CursorNotFound",
	CodeNamespaceExists:       "NamespaceExists",
	CodeCommandNotFound:       "CommandNotFound",
	CodeImmutableField:        "ImmutableField",
	CodeIndexOptionsConflict:  "IndexOptionsConflict",
	CodeIndexKeySpecsConflict: "IndexKeySpecsConflict",
	CodeDuplicateKey:          "DuplicateKey",
	CodeProjectionMixed:       "Location31254",
	CodeInvalidNamespace:      "InvalidNamespace",
	CodeOperationFailed:       "OperationFailed",
	CodeWriteConflict:         "WriteConflict",
}

// Error is a database error carrying a MongoDB-compatible code.
type Error struct {
	Code    int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", codeNames[e.Code], e.Message)
}

// CodeName returns the symbolic name of the error code.
func (e *Error) CodeName() string {
	if n, ok := codeNames[e.Code]; ok {
		return n
	}
	return "Location" + fmt.Sprint(e.Code)
}

// Errf builds a coded error.
func Errf(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsError converts err to *Error, wrapping unknown errors as InternalError.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	if e, ok := err.(*Error); ok {
		return e
	}
	return &Error{Code: CodeInternal, Message: err.Error()}
}
