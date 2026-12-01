// Package all imports every built-in SQL driver supported by server-go/db.
package all

import (
	_ "github.com/FlyTOmeLight/server-go/db/clickhouse"
	_ "github.com/FlyTOmeLight/server-go/db/gaussdb"
	_ "github.com/FlyTOmeLight/server-go/db/mysql"
	_ "github.com/FlyTOmeLight/server-go/db/postgres"
	_ "github.com/FlyTOmeLight/server-go/db/sqlite"
)
