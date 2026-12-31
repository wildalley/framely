package ocr

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The optional benchmark generates its labels outside Go. Only the original
// PNGs are provided to recognition, grid detection, extraction and TSV export.
func TestTableOCRFixtures(t *testing.T) {
	root := os.Getenv("FRAMELY_TABLE_FIXTURES")
	if root == "" {
		t.Skip("run scripts/benchmark-tables.py")
	}
	Close()
	t.Cleanup(Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var tables [][][]string
	var structures []Table
	for i := 0; ; i++ {
		f, err := os.Open(filepath.Join(root, strconv.Itoa(i)+".png"))
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pic, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(pic.Bounds())
		draw.Draw(img, img.Bounds(), pic, pic.Bounds().Min, draw.Src)
		result, err := RecognizePrepared(ctx, func(context.Context) (*image.RGBA, error) { return img, nil }, nil)
		if err != nil {
			t.Fatalf("fixture %d: %v", i, err)
		}
		table := result.Table()
		structures = append(structures, table)
		reader := csv.NewReader(strings.NewReader(table.TSV()))
		reader.Comma = '\t'
		rows, err := reader.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		tables = append(tables, rows)
	}
	if len(tables) == 0 {
		t.Fatal("no fixtures")
	}
	data, err := json.Marshal(structures)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "structure.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(tables)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tables.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
