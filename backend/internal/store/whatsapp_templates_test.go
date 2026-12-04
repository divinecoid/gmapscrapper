package store_test

import (
	"testing"

	"gmapscraper/internal/store"
	"gmapscraper/internal/store/storetest"
)

func TestDeletedWhatsAppTemplatesStayDeleted(t *testing.T) {
	url := storetest.URL(t)
	open := func() *store.Store {
		t.Helper()
		s, err := store.Open(url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	before := open()
	list, err := before.WhatsAppTemplates()
	if err != nil || len(list.Templates) == 0 {
		t.Fatalf("template awal: %+v, %v", list, err)
	}
	for _, template := range list.Templates {
		if err := before.DeleteWhatsAppTemplate(template.ID); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := open().WhatsAppTemplates(); err != nil || len(list.Templates) != 0 || list.DefaultTemplateID != nil {
		t.Fatalf("template muncul kembali setelah restart: %+v, %v", list, err)
	}
}
