package storage

import (
	"database/sql/driver"
	"fmt"
	"regexp"

	"modernc.org/sqlite"
)

// The REGEXP scalar function is not built in to SQLite. Registering at package
// init time guarantees every connection created afterwards has the function;
// registering after a connection is established would not affect that connection.
func init() {
	sqlite.MustRegisterScalarFunction("regexp", 2,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			pattern := fmt.Sprint(args[0])
			re, err := regexp.Compile(pattern)
			if err != nil {
				return false, nil
			}
			return re.MatchString(fmt.Sprint(args[1])), nil
		})
}
