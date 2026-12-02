package recipients

import "testing"

func TestImportContactPreferenceColumn(t *testing.T) {
	input := "Imię;Nazwisko;E-mail;Telefon;Typ;Preferencja\n" +
		"Jan;Kowalski;jan.kowalski@example.test;+48500100101;rodzic;e-mail\n" +
		"Ola;Nowak;ola.nowak@example.test;+48500100102;rodzic;SMS\n" +
		"Ewa;Lis;ewa.lis@example.test;+48500100103;rodzic;\n" +
		"Piotr;Wolny;piotr.wolny@example.test;+48500100104;rodzic;brak\n" +
		"Adam;Zly;adam.zly@example.test;+48500100105;rodzic;gołąb pocztowy\n"
	got, err := parseReport([]byte(input))
	if err != nil {
		t.Fatalf("parseReport() error = %v", err)
	}
	want := map[string]ContactPreference{
		"Jan": ChannelEmail, "Ola": ChannelSMS, "Ewa": NoPreference, "Piotr": NoPreference,
	}
	if len(got.Valid) != len(want) {
		t.Fatalf("valid rows = %d, want %d", len(got.Valid), len(want))
	}
	for _, v := range got.Valid {
		if v.Recipient.ContactPreference != want[v.Recipient.FirstName] {
			t.Errorf("%s: preference %q, want %q", v.Recipient.FirstName, v.Recipient.ContactPreference, want[v.Recipient.FirstName])
		}
	}
	if len(got.Invalid) != 1 || got.Invalid[0].Row != 6 || got.Invalid[0].Errors[0].Field != "contact_preference" {
		t.Errorf("invalid = %+v, want row 6 rejected on contact_preference", got.Invalid)
	}
}

func TestImportWithoutPreferenceColumn(t *testing.T) {
	got, err := parseReport([]byte("imie,nazwisko,email,telefon,typ\nJan,Kowalski,jan.kowalski@example.test,,rodzic\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Valid) != 1 || got.Valid[0].Recipient.ContactPreference != NoPreference {
		t.Errorf("valid = %+v, want one row with no preference", got.Valid)
	}
}
