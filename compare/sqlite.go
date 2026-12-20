package main

import (
	"database/sql"
	"errors"
	"time"

	_ "github.com/mattn/go-sqlite3" // "sqlite3": the original one, in C
	_ "modernc.org/sqlite"          // "sqlite": the same, translated to Go
)

type sqliteDB struct {
	db                              *sql.DB
	insert, get, byClient, all, add *sql.Stmt
}

func openSQLite(driver, path string) (engine, error) {
	// With synchronous=FULL each commit waits for the disk, also with the WAL.
	options := "?_journal_mode=WAL&_synchronous=FULL&_busy_timeout=30000"
	if driver == "sqlite" {
		options = "?_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(30000)"
	}
	db, err := sql.Open(driver, "file:"+path+options)
	if err != nil {
		return nil, err
	}
	db.SetMaxIdleConns(16) // otherwise it would open and close them all the time
	s := &sqliteDB{db: db}
	if err := s.prepare(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *sqliteDB) prepare() error {
	var mode string
	var synchronous int
	err := errors.Join(s.db.QueryRow("PRAGMA journal_mode").Scan(&mode), s.db.QueryRow("PRAGMA synchronous").Scan(&synchronous))
	if err != nil {
		return err
	}
	if mode != "wal" || synchronous != 2 {
		return errors.New("the options have not been applied")
	}
	_, err = s.db.Exec(`
		CREATE TABLE IF NOT EXISTS invoices (id INTEGER PRIMARY KEY, client INTEGER NOT NULL,
			date INTEGER NOT NULL, total INTEGER NOT NULL, notes TEXT NOT NULL);
		CREATE INDEX IF NOT EXISTS client ON invoices (client)`)
	if err != nil {
		return err
	}
	for stmt, text := range map[**sql.Stmt]string{
		&s.insert:   "INSERT INTO invoices (id, client, date, total, notes) VALUES (?, ?, ?, ?, ?)",
		&s.get:      "SELECT id, client, date, total, notes FROM invoices WHERE id = ?",
		&s.byClient: "SELECT id, client, date, total, notes FROM invoices WHERE client = ?",
		&s.all:      "SELECT id, client, date, total, notes FROM invoices",
		&s.add:      "UPDATE invoices SET total = total + ? WHERE id = ?",
	} {
		if *stmt, err = s.db.Prepare(text); err != nil {
			return err
		}
	}
	return nil
}

func (s *sqliteDB) Insert(l []Invoice) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insert := tx.Stmt(s.insert)
	for i := range l {
		inv := &l[i]
		if _, err := insert.Exec(inv.ID, inv.Client, inv.Date.UnixMicro(), inv.Total, inv.Notes); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func sqliteScan(scan func(...any) error) (inv Invoice, err error) {
	var date int64
	err = scan(&inv.ID, &inv.Client, &date, &inv.Total, &inv.Notes)
	inv.Date = time.UnixMicro(date).UTC()
	return inv, err
}

func (s *sqliteDB) Get(id int64) (Invoice, error) { return sqliteScan(s.get.QueryRow(id).Scan) }

// The records are brought to Go, like in the others. If only the sum were
// wanted, SUM(total) would be faster.
func (s *sqliteDB) sum(stmt *sql.Stmt, args ...any) (n int, total int64, err error) {
	rows, err := stmt.Query(args...)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		inv, err := sqliteScan(rows.Scan)
		if err != nil {
			return 0, 0, err
		}
		n++
		total += inv.Total
	}
	return n, total, rows.Err()
}

func (s *sqliteDB) ByClient(client int64) (int64, error) {
	_, total, err := s.sum(s.byClient, client)
	return total, err
}

func (s *sqliteDB) Scan() (int, int64, error) { return s.sum(s.all) }

func (s *sqliteDB) AddTotal(id, n int64) error {
	_, err := s.add.Exec(n, id)
	return err
}

func (s *sqliteDB) Close() error { return s.db.Close() }
