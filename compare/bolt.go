package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"time"

	bolt "go.etcd.io/bbolt"
)

// bbolt only has sorted keys and values: the encoding of the records and the
// index have to be written by hand. This encoding is about as fast as it can be;
// with encoding/json, which is what many programs use, it would be slower.
type boltDB struct{ db *bolt.DB }

var (
	boltInvoices = []byte("invoices")
	boltByClient = []byte("client")
)

func openBolt(path string) (engine, error) {
	db, err := bolt.Open(path, 0o600, nil)
	if err != nil {
		return nil, err
	}
	err = db.Update(func(tx *bolt.Tx) error {
		_, err1 := tx.CreateBucketIfNotExists(boltInvoices)
		_, err2 := tx.CreateBucketIfNotExists(boltByClient)
		return errors.Join(err1, err2)
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return &boltDB{db}, nil
}

func boltKey(id int64) []byte { return binary.BigEndian.AppendUint64(nil, uint64(id)) }

func boltEncode(i *Invoice) []byte {
	b := make([]byte, 0, 24+len(i.Notes))
	b = binary.LittleEndian.AppendUint64(b, uint64(i.Client))
	b = binary.LittleEndian.AppendUint64(b, uint64(i.Date.UnixMicro()))
	b = binary.LittleEndian.AppendUint64(b, uint64(i.Total))
	return append(b, i.Notes...)
}

func boltDecode(k, v []byte) (Invoice, error) {
	if len(k) != 8 || len(v) < 24 {
		return Invoice{}, errors.New("there is no such invoice")
	}
	return Invoice{
		ID:     int64(binary.BigEndian.Uint64(k)),
		Client: int64(binary.LittleEndian.Uint64(v)),
		Date:   time.UnixMicro(int64(binary.LittleEndian.Uint64(v[8:]))).UTC(),
		Total:  int64(binary.LittleEndian.Uint64(v[16:])),
		Notes:  string(v[24:]),
	}, nil
}

func (b *boltDB) Insert(l []Invoice) error {
	return b.db.Update(func(tx *bolt.Tx) error {
		invoices, byClient := tx.Bucket(boltInvoices), tx.Bucket(boltByClient)
		for i := range l {
			key := boltKey(l[i].ID)
			if invoices.Get(key) != nil { // the others check it too
				return errors.New("duplicate")
			}
			if err := invoices.Put(key, boltEncode(&l[i])); err != nil {
				return err
			}
			if err := byClient.Put(append(boltKey(l[i].Client), key...), nil); err != nil {
				return err
			}
		}
		return nil
	})
}

func (b *boltDB) Get(id int64) (inv Invoice, err error) {
	err = b.db.View(func(tx *bolt.Tx) error {
		key := boltKey(id)
		inv, err = boltDecode(key, tx.Bucket(boltInvoices).Get(key))
		return err
	})
	return inv, err
}

func (b *boltDB) ByClient(client int64) (total int64, err error) {
	err = b.db.View(func(tx *bolt.Tx) error {
		invoices, c, prefix := tx.Bucket(boltInvoices), tx.Bucket(boltByClient).Cursor(), boltKey(client)
		for k, _ := c.Seek(prefix); bytes.HasPrefix(k, prefix); k, _ = c.Next() {
			inv, err := boltDecode(k[8:], invoices.Get(k[8:]))
			if err != nil {
				return err
			}
			total += inv.Total
		}
		return nil
	})
	return total, err
}

func (b *boltDB) Scan() (n int, total int64, err error) {
	err = b.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(boltInvoices).ForEach(func(k, v []byte) error {
			inv, err := boltDecode(k, v)
			n++
			total += inv.Total
			return err
		})
	})
	return n, total, err
}

func (b *boltDB) AddTotal(id, n int64) error {
	return b.db.Update(func(tx *bolt.Tx) error {
		invoices, key := tx.Bucket(boltInvoices), boltKey(id)
		inv, err := boltDecode(key, invoices.Get(key))
		if err != nil {
			return err
		}
		inv.Total += n
		return invoices.Put(key, boltEncode(&inv))
	})
}

func (b *boltDB) Close() error { return b.db.Close() }
