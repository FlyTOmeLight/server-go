package migrate

import (
	"database/sql"
	"os"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
)

func TestSplitMySQLStatements(t *testing.T) {
	script := `-- comment with ;
CREATE TABLE ` + "`table;name`" + ` (value TEXT);
/* comment with ; */ INSERT INTO ` + "`table;name`" + ` VALUES ('semi;colon', 'two''quotes', 'escaped\';quote');
# another ; comment
DELIMITER $$
CREATE PROCEDURE add_value()
BEGIN
	INSERT INTO ` + "`table;name`" + ` VALUES ('$$');
END$$
DELIMITER ;
/*!80000 SET @example = 'still;quoted' */;
-- trailing comment only;`
	statements, err := splitMySQLStatements(script, "")
	require.NoError(t, err)
	require.Len(t, statements, 4)
	require.Contains(t, statements[0], "CREATE TABLE `table;name`")
	require.Contains(t, statements[1], `'escaped\';quote'`)
	require.Equal(
		t,
		"CREATE PROCEDURE add_value()\nBEGIN\n\tINSERT INTO `table;name` VALUES ('$$');\nEND",
		statements[2],
	)
	require.Equal(t, "/*!80000 SET @example = 'still;quoted' */", statements[3])

	statements, err = splitMySQLStatements(`SELECT 'final backslash\'; SELECT "x;y";`, "NO_BACKSLASH_ESCAPES")
	require.NoError(t, err)
	require.Len(t, statements, 2)
	_, err = splitMySQLStatements(`SELECT 1; SELECT 'unterminated`, "")
	require.Error(t, err)
}

func TestSplitMySQLCompoundStatements(t *testing.T) {
	body := `CREATE TRIGGER audit_insert BEFORE INSERT ON items FOR EACH ROW
BEGIN
	IF NEW.label IS NULL THEN
		SET NEW.label = 'delimiter // stays quoted';
	END IF;
END`
	statements, err := splitMySQLStatements("  delimiter //\r\n"+body+"//\r\nDELIMITER ;\nSELECT 1;", "")
	require.NoError(t, err)
	require.Equal(t, []string{body, "SELECT 1"}, statements)

	for _, tc := range []struct{ script, message string }{
		{script: "SELECT 1;\n" + body + ";\nSELECT 2;", message: "BEGIN ... END body requires a custom DELIMITER"},
		{script: "BEGIN NOT ATOMIC SELECT 1; END;", message: "BEGIN NOT ATOMIC body requires a custom DELIMITER"},
		{script: "CREATE PROCEDURE p() IF 1 THEN SELECT 1; END IF;", message: "compound routine body requires a custom DELIMITER"},
		{script: "DELIMITER", message: "unsupported MySQL DELIMITER"},
		{script: "DELIMITER // -- annotation", message: "unsupported MySQL DELIMITER"},
		{script: "DELIMITER word\n" + body + "word", message: "unsupported MySQL DELIMITER"},
		{script: "DELIMITER /\n" + body + "/", message: "unsupported MySQL DELIMITER"},
		{script: "DELIMITER //\n" + body + ";", message: "unterminated MySQL statement"},
		{script: "DELIMITER //\n" + body + ";\nDELIMITER ;", message: "before the current statement was terminated"},
	} {
		statements, err := splitMySQLStatements(tc.script, "")
		require.ErrorContains(t, err, tc.message)
		require.Nil(t, statements)
	}
	statements, err = splitMySQLStatements("BEGIN WORK; SELECT 'BEGIN'; COMMIT;", "")
	require.NoError(t, err)
	require.Equal(t, []string{"BEGIN WORK", "SELECT 'BEGIN'", "COMMIT"}, statements)
	statements, err = splitMySQLStatements("CREATE TABLE event (begin INT);", "")
	require.NoError(t, err)
	require.Equal(t, []string{"CREATE TABLE event (begin INT)"}, statements)
	scalarRoutine := "CREATE FUNCTION f(x INT) RETURNS INT DETERMINISTIC RETURN IF(x > 0, 1, 0);\n" +
		"CREATE FUNCTION g(x INT) RETURNS INT DETERMINISTIC RETURN CASE WHEN x > 0 THEN 1 ELSE 0 END;\n" +
		"CREATE PROCEDURE p_scalar() SELECT IF(1 = 1, 'a', 'b');"
	statements, err = splitMySQLStatements(scalarRoutine, "")
	require.NoError(t, err)
	require.Equal(t, []string{
		"CREATE FUNCTION f(x INT) RETURNS INT DETERMINISTIC RETURN IF(x > 0, 1, 0)",
		"CREATE FUNCTION g(x INT) RETURNS INT DETERMINISTIC RETURN CASE WHEN x > 0 THEN 1 ELSE 0 END",
		"CREATE PROCEDURE p_scalar() SELECT IF(1 = 1, 'a', 'b')",
	}, statements)
}

func TestMySQLMigrationScriptsAndHistory(t *testing.T) {
	dsn := os.Getenv("SERVER_GO_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("SERVER_GO_TEST_MYSQL_DSN not set")
	}
	config, err := mysqldriver.ParseDSN(dsn)
	require.NoError(t, err)
	config.MultiStatements = false
	config.ParseTime = false
	connector, err := mysqldriver.NewConnector(config)
	require.NoError(t, err)
	pool := sql.OpenDB(connector)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	ctx := t.Context()

	migration := Migration{
		Version: 1, Name: "items",
		UpSQL: `CREATE TABLE migration_items (label VARCHAR(64) PRIMARY KEY);
		DELIMITER //
		CREATE PROCEDURE migration_add_label()
		BEGIN
			INSERT INTO migration_items VALUES ('semi;colon');
			INSERT INTO migration_items VALUES ('second');
		END//
		DELIMITER ;
		CALL migration_add_label();`,
		DownSQL: `DROP PROCEDURE migration_add_label;
		DELETE FROM migration_items WHERE label = 'semi;colon';
		DROP TABLE migration_items;`,
	}
	runner, err := New(pool, "mysql", WithMigrations(migration))
	require.NoError(t, err)
	status, err := runner.Status(ctx)
	require.NoError(t, err)
	require.Len(t, status, 1)
	require.False(t, status[0].Applied)
	var count int
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema = DATABASE() AND table_name IN ('schema_migrations', 'migration_items')`).Scan(&count))
	require.Zero(t, count, "migration test requires a clean database and Status must not create history")
	t.Cleanup(func() {
		_, _ = pool.Exec("DROP PROCEDURE IF EXISTS migration_add_label")
		_, _ = pool.Exec("DROP TABLE IF EXISTS migration_items")
		_, _ = pool.Exec("DROP TABLE IF EXISTS schema_migrations")
	})
	require.NoError(t, runner.Up(ctx))
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM migration_items").Scan(&count))
	require.Equal(t, 2, count)

	var columnType string
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT COLUMN_TYPE FROM information_schema.columns
		WHERE table_schema = DATABASE() AND table_name = 'schema_migrations' AND column_name = 'applied_at'`).Scan(&columnType))
	require.Equal(t, "datetime(6)", columnType)
	_, err = pool.ExecContext(ctx, "UPDATE schema_migrations SET applied_at = '2040-03-28 08:30:00.123456'")
	require.NoError(t, err)
	status, err = runner.Status(ctx)
	require.NoError(t, err)
	require.True(t, status[0].Applied)
	require.Equal(t, time.Date(2040, 3, 28, 8, 30, 0, 123456000, time.UTC), status[0].AppliedAt)
	require.NoError(t, runner.Down(ctx, 1))
	status, err = runner.Status(ctx)
	require.NoError(t, err)
	require.False(t, status[0].Applied)
}
