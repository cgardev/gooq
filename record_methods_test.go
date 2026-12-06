package gooq

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
)

func TestRecordGenericMethods(t *testing.T) {
	resetFake()
	queueRows(
		[]string{"id", "title", "price"},
		[]driver.Value{int64(42), "Go 1.27", float64(39.5)},
	)
	db := openFakeDB()
	defer db.Close()

	rec, err := Select(Book.ID, Book.Title, Book.Price).From(Book).FetchSingle(context.Background(), db)
	if err != nil {
		t.Fatalf("FetchSingle error: %v", err)
	}

	// Infer T from Field[int64], StringField (which embeds Field[string]), and Field[float64].
	id, err := rec.Field(Book.ID)
	if err != nil || id != 42 {
		t.Fatalf("rec.Field(Book.ID) = (%d, %v), want (42, nil)", id, err)
	}
	title, err := rec.Field(Book.Title)
	if err != nil || title != "Go 1.27" {
		t.Fatalf("rec.Field(Book.Title) = (%q, %v), want (\"Go 1.27\", nil)", title, err)
	}
	price, err := rec.Field(Book.Price)
	if err != nil || price != 39.5 {
		t.Fatalf("rec.Field(Book.Price) = (%v, %v), want (39.5, nil)", price, err)
	}

	var nilField Field[string]
	if _, err := rec.Field(nilField); !errors.Is(err, ErrNilOperand) {
		t.Errorf("rec.Field(nil) err = %v, want ErrNilOperand", err)
	}

	vName, err := rec.Value[string]("TITLE")
	if err != nil || vName != "Go 1.27" {
		t.Errorf("rec.Value[string] = (%q, %v)", vName, err)
	}
	vIdx, err := rec.ValueAt[int64](0)
	if err != nil || vIdx != 42 {
		t.Errorf("rec.ValueAt[int64](0) = (%d, %v)", vIdx, err)
	}
}

func TestRecordUnpack(t *testing.T) {
	if v1 := (Record1[int]{V1: 1}).Unpack(); v1 != 1 {
		t.Errorf("Record1.Unpack = %d", v1)
	}
	if v1, v2 := (Record2[int, string]{V1: 1, V2: "a"}).Unpack(); v1 != 1 || v2 != "a" {
		t.Errorf("Record2.Unpack = (%d, %q)", v1, v2)
	}
	if v1, v2, v3 := (Record3[int, string, bool]{V1: 1, V2: "a", V3: true}).Unpack(); v1 != 1 || v2 != "a" || !v3 {
		t.Errorf("Record3.Unpack = (%d, %q, %v)", v1, v2, v3)
	}
	if a, b, c, d := (Record4[int, int, int, int]{V1: 1, V2: 2, V3: 3, V4: 4}).Unpack(); a != 1 || b != 2 || c != 3 || d != 4 {
		t.Errorf("Record4.Unpack = (%d, %d, %d, %d)", a, b, c, d)
	}
	if a, b, c, d, e := (Record5[int, int, int, int, int]{V1: 1, V2: 2, V3: 3, V4: 4, V5: 5}).Unpack(); a+b+c+d+e != 15 {
		t.Errorf("Record5.Unpack sum = %d", a+b+c+d+e)
	}
	if a, b, c, d, e, f := (Record6[int, int, int, int, int, int]{V1: 1, V2: 2, V3: 3, V4: 4, V5: 5, V6: 6}).Unpack(); a+b+c+d+e+f != 21 {
		t.Errorf("Record6.Unpack sum = %d", a+b+c+d+e+f)
	}
}
