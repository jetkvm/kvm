package kvm

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	testOIDCN      = asn1.ObjectIdentifier{2, 5, 4, 3}
	testOIDO       = asn1.ObjectIdentifier{2, 5, 4, 10}
	testOIDOU      = asn1.ObjectIdentifier{2, 5, 4, 11}
	testOIDUID     = asn1.ObjectIdentifier{0, 9, 2342, 19200300, 100, 1, 1}
	testOIDDC      = asn1.ObjectIdentifier{0, 9, 2342, 19200300, 100, 1, 25}
	testOIDEmail   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 1}
	testOIDUnknown = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 32473, 1} // the OID arc reserved for examples
)

// testRDN is one RDN with the given attributes.
func testRDN(attributes ...pkix.AttributeTypeAndValue) pkix.RelativeDistinguishedNameSET {
	return attributes
}

func testATV(oid asn1.ObjectIdentifier, value any) pkix.AttributeTypeAndValue {
	return pkix.AttributeTypeAndValue{Type: oid, Value: value}
}

// newTestCertNamed returns a self-signed CA whose subject and issuer are
// exactly the given RDNs, in encoding order.
func newTestCertNamed(t *testing.T, rdns ...pkix.RelativeDistinguishedNameSET) *x509.Certificate {
	t.Helper()
	name, err := asn1.Marshal(pkix.RDNSequence(rdns))
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		RawSubject:            name,
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestExtraCANames(t *testing.T) {
	dcCom := testRDN(testATV(testOIDDC, "com"))
	dcExample := testRDN(testATV(testOIDDC, "example"))
	cn := func(value string) pkix.RelativeDistinguishedNameSET { return testRDN(testATV(testOIDCN, value)) }

	for _, tc := range []struct {
		name string
		rdns []pkix.RelativeDistinguishedNameSET
		want string
	}{
		{"domain components", []pkix.RelativeDistinguishedNameSET{dcCom, dcExample, cn("Example Root")},
			"CN=Example Root,DC=example,DC=com"},
		{"email address and UID", []pkix.RelativeDistinguishedNameSET{
			testRDN(testATV(testOIDO, "Example")), testRDN(testATV(testOIDUID, "ca1")),
			testRDN(testATV(testOIDEmail, "ca@example.com")), cn("Example Root")},
			"CN=Example Root,emailAddress=ca@example.com,UID=ca1,O=Example"},
		{"order of the certificate", []pkix.RelativeDistinguishedNameSET{
			cn("Example Root"), testRDN(testATV(testOIDOU, "one")), testRDN(testATV(testOIDOU, "two"))},
			"OU=two,OU=one,CN=Example Root"},
		{"unknown OID", []pkix.RelativeDistinguishedNameSET{dcCom, testRDN(testATV(testOIDUnknown,
			// IA5String, where Go would marshal this text as PrintableString.
			asn1.RawValue{Tag: asn1.TagIA5String, Bytes: []byte("example")}))},
			"1.3.6.1.4.1.32473.1=#16076578616d706c65,DC=com"},
		{"multi-valued RDN", []pkix.RelativeDistinguishedNameSET{
			dcCom, testRDN(testATV(testOIDCN, "Example Root"), testATV(testOIDUID, "ca1"))},
			// DER sorts the members of a SET, so UID is encoded first.
			"UID=ca1+CN=Example Root,DC=com"},
		{"separators", []pkix.RelativeDistinguishedNameSET{cn(`a,DC=b+UID=c;"<d>"\`)},
			`CN=a\,DC=b\+UID=c\;\"\<d\>\"\\`},
		{"leading and trailing space", []pkix.RelativeDistinguishedNameSET{cn(" a b ")}, `CN=\ a b\ `},
		{"leading hash", []pkix.RelativeDistinguishedNameSET{cn("#a#")}, `CN=\#a#`},
		{"control and formatting characters", []pkix.RelativeDistinguishedNameSET{cn("a\x00b\nc\u202ed\u2028")},
			`CN=a\00b\0Ac\E2\80\AEd\E2\80\A8`},
		{"invisible characters", []pkix.RelativeDistinguishedNameSET{
			cn("a\u00a0b\u3164c\ufe0fd\u034fe\u2800f\ue000")},
			`CN=a\C2\A0b\E3\85\A4c\EF\B8\8Fd\CD\8Fe\E2\A0\80f\EE\80\80`},
		{"mixed direction", []pkix.RelativeDistinguishedNameSET{dcCom, cn("ab \u05d0\u05d1, DC=x \u0627\u061f 1")},
			`CN=ab \D7\90\D7\91\, DC=x \D8\A7\D8\9F 1,DC=com`},
		{"other left-to-right scripts", []pkix.RelativeDistinguishedNameSET{cn("Пример 例 λ")}, "CN=Пример 例 λ"},
		{"forged markers", []pkix.RelativeDistinguishedNameSET{cn("<shortened>")}, `CN=\<shortened\>`},
		{"non-ASCII", []pkix.RelativeDistinguishedNameSET{cn("Exämple ")}, `CN=Exämple\ `},
		{"empty", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cert := newTestCertNamed(t, tc.rdns...)
			if got := extraCAName(cert.RawSubject, cert.Subject); got != tc.want {
				t.Errorf("subject = %q, want %q", got, tc.want)
			}
			if got := extraCAName(cert.RawIssuer, cert.Issuer); got != tc.want {
				t.Errorf("issuer = %q, want %q", got, tc.want)
			}
		})
	}
}

// crypto/x509 refuses a certificate with such a value, so this calls the
// formatter for one attribute directly.
func TestExtraCANameValueThatIsNotAString(t *testing.T) {
	attribute := extraCAAttribute{Type: testOIDCN, Value: asn1.RawValue{FullBytes: []byte{0x02, 0x01, 0x05}}}
	var out extraCANameWriter
	out.attribute(attribute, int64(5))
	if got, want := out.String(), "CN=#020105"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestExtraCADetailsUseTheFormattedNames(t *testing.T) {
	cert := newTestCertNamed(t,
		testRDN(testATV(testOIDDC, "com")),
		testRDN(testATV(testOIDDC, "example")),
		testRDN(testATV(testOIDCN, "Example Root")))
	got := checkExtraCA(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})))
	if got.Error != "" || len(got.Certificates) != 1 {
		t.Fatalf("check = %+v", got)
	}
	sum := sha256.Sum256(cert.Raw)
	want := ExtraCACertificate{
		Subject:     "CN=Example Root,DC=example,DC=com",
		Issuer:      "CN=Example Root,DC=example,DC=com",
		NotBefore:   cert.NotBefore.UTC(),
		NotAfter:    cert.NotAfter.UTC(),
		Fingerprint: strings.ReplaceAll(fmt.Sprintf("% X", sum[:]), " ", ":"),
		IsCA:        true,
	}
	if got.Certificates[0] != want {
		t.Errorf("certificate = %+v, want %+v", got.Certificates[0], want)
	}
}

func TestExtraCARightToLeftScriptsAreEscaped(t *testing.T) {
	for _, name := range []string{
		"Adlam", "Arabic", "Avestan", "Chorasmian", "Cypriot", "Elymaic", "Hanifi_Rohingya", "Hatran",
		"Hebrew", "Imperial_Aramaic", "Inscriptional_Pahlavi", "Inscriptional_Parthian", "Kharoshthi",
		"Lydian", "Mandaic", "Manichaean", "Mende_Kikakui", "Meroitic_Cursive", "Meroitic_Hieroglyphs",
		"Nabataean", "Nko", "Old_Hungarian", "Old_North_Arabian", "Old_Sogdian", "Old_South_Arabian",
		"Old_Turkic", "Old_Uyghur", "Palmyrene", "Phoenician", "Psalter_Pahlavi", "Samaritan", "Sogdian",
		"Syriac", "Thaana", "Yezidi",
	} {
		table := unicode.Scripts[name]
		if table == nil {
			t.Errorf("no script %s", name)
			continue
		}
		for c := rune(0); c <= unicode.MaxRune; c++ {
			if unicode.Is(table, c) && !extraCAHidden(c) {
				t.Errorf("%s: %U is not escaped", name, c)
				break
			}
		}
	}
}

func TestExtraCANameIsBounded(t *testing.T) {
	cn := func(value string) string {
		cert := newTestCertNamed(t, testRDN(testATV(testOIDCN, value)))
		return extraCAName(cert.RawSubject, cert.Subject)
	}
	exact := strings.Repeat("a", extraCAMaxName-len("CN="))
	if got := cn(exact); got != "CN="+exact {
		t.Errorf("a name at the limit was changed: %q", got)
	}
	// The marker's < and > take six bytes each in JSON.
	kept := extraCAMaxName - len("CN=") - extraCAJSONLen(extraCANameShortened)
	if got, want := cn(exact+"a"), "CN="+strings.Repeat("a", kept)+extraCANameShortened; got != want {
		t.Errorf("one over the limit: %q", got)
	}
	// Whole characters and escapes only, whatever they cost.
	for _, piece := range []string{"&", ",", "例", "\x00", "\u05d0"} {
		got := cn(strings.Repeat(piece, 2000))
		body, shortened := strings.CutSuffix(got, extraCANameShortened)
		var one extraCANameWriter
		one.value(piece)
		if !shortened || extraCAJSONLen(got) > extraCAMaxName || !utf8.ValidString(got) ||
			strings.ReplaceAll(strings.TrimPrefix(body, "CN="), one.String(), "") != "" {
			t.Errorf("%q: %q", piece, got)
		}
	}
	// The hex form is bounded too.
	cert := newTestCertNamed(t, testRDN(testATV(testOIDUnknown, strings.Repeat("a", 2000))))
	if got := extraCAName(cert.RawSubject, cert.Subject); !strings.HasSuffix(got, extraCANameShortened) ||
		extraCAJSONLen(got) > extraCAMaxName {
		t.Errorf("hex form: %q", got)
	}
}

func TestExtraCAAnswersStayInTheTransportBudget(t *testing.T) {
	// & is the most expensive character in JSON that a value keeps as it is.
	long := strings.Repeat("&", 1200)
	bundle := func(count int) (out []byte) {
		for i := range count {
			cert := newTestCertNamed(t, testRDN(testATV(testOIDCN, fmt.Sprintf("%d%s", i, long))))
			out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})...)
		}
		return out
	}
	fits := func(what string, answer any, certs []ExtraCACertificate, count int) {
		encoded, err := json.Marshal(answer)
		if err != nil {
			t.Fatal(err)
		}
		if len(certs) != count || !strings.HasSuffix(certs[0].Subject, extraCANameShortened) {
			t.Fatalf("%s: %d certificates", what, len(certs))
		}
		// Room is left for the JSON-RPC envelope.
		if len(encoded) > 200<<10 {
			t.Errorf("%s: %d bytes", what, len(encoded))
		}
	}

	check := checkExtraCA(string(bundle(extraCAMaxCerts)))
	if check.Error != "" {
		t.Fatal(check.Error)
	}
	fits("check", check, check.Certificates, extraCAMaxCerts)

	path := useExtraCAPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bundle(extraCAMaxListed+1), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := rpcGetExtraCA()
	if err != nil {
		t.Fatal(err)
	}
	fits("get", state, state.Certificates, extraCAMaxListed)
}

func TestExtraCANameThatCannotBeShown(t *testing.T) {
	marshal := func(value any) []byte {
		der, err := asn1.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}
	one := testATV(testOIDCN, "a\nb")
	two := testATV(testOIDO, "Example")
	good := marshal(pkix.RDNSequence{testRDN(one)})
	names := func(atvs ...pkix.AttributeTypeAndValue) pkix.Name { return pkix.Name{Names: atvs} }
	if got := extraCAName(good, names(one)); got != `CN=a\0Ab` {
		t.Fatalf("control case: %q", got)
	}
	extra := marshal([]any{extraCATestSET{{testOIDCN, "a", "ignored"}}})

	for _, tc := range []struct {
		name   string
		raw    []byte
		parsed pkix.Name
	}{
		{"not DER", []byte("junk"), names(one)},
		{"truncated", good[:len(good)-1], names(one)},
		{"trailing data", append(append([]byte{}, good...), 0x05, 0x00), names(one)},
		{"element after the value", extra, names(testATV(testOIDCN, "a"))},
		{"empty RDN", marshal(pkix.RDNSequence{testRDN()}), names()},
		{"other OID", good, names(two)},
		{"too few values", good, names()},
		{"values left over", good, names(one, two)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := extraCAName(tc.raw, tc.parsed); got != extraCANameUnshown {
				t.Errorf("got %q", got)
			}
		})
	}
}

// extraCATestSET is an RDN whose attribute has an element after the value.
type extraCATestSET []struct {
	Type  asn1.ObjectIdentifier
	Value string
	Extra string
}
