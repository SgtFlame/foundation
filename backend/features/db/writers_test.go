package db

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"gorm.io/gorm"
)

type tally struct {
	Model
	N int
}

// Transactions that read and then write, many at once, each wait for their
// turn on a file database: none is refused and none loses another's change
// (forge 099-034).
func TestWritersTakeTurns(t *testing.T) {
	if os.Getenv(TestPostgresEnv) != "" {
		t.Skip("PostgreSQL gives no such turns: a transaction locks the row it means to change")
	}
	gdb, err := Open(WithPath(filepath.Join(t.TempDir(), "turns.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(&tally{}); err != nil {
		t.Fatal(err)
	}
	one := tally{}
	if err := gdb.Create(&one).Error; err != nil {
		t.Fatal(err)
	}
	const people, times = 20, 10
	var wg sync.WaitGroup
	for range people {
		wg.Go(func() {
			for range times {
				err := gdb.Transaction(func(tx *gorm.DB) error {
					var got tally
					if err := tx.First(&got, one.ID).Error; err != nil {
						return err
					}
					return tx.Model(&got).Update("n", got.N+1).Error
				})
				if err != nil {
					t.Errorf("a writer was refused: %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
	var got tally
	if err := gdb.First(&got, one.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.N != people*times {
		t.Fatalf("counted %d of %d", got.N, people*times)
	}
}
