# Recognizers

anonde ships **127 pattern recognizers**, emitting 99 entity types, plus
pluggable **NER backends**. Pattern recognizers handle structured PII (IDs,
phone numbers, emails, IBANs); NER catches unstructured PII (people,
organisations, locations, ages, professions).

The list below is the default engine's registry (`anonde.DefaultAnalyzerEngine()`).
A running server lists what it can detect at `GET /v1/entities`
(`?language=de` for one language), and `anonde-scan --list-entities` prints
the entity types offline ([CLI.md](CLI.md)). To add recognizers or turn
built-in ones off without writing Go, use a config file
([CONFIG.md](CONFIG.md)).

## Pattern recognizers (127)

Score is each pattern's confidence band; recognizers that validate via
checksums score higher than pure-regex ones. Recognizers marked *new* are
described in [Country and generic recognizers added for Presidio
parity](#country-and-generic-recognizers-added-for-presidio-parity).

| Region | Recognizers |
|---|---|
| Generic / international | `EmailRecognizer` (also internationalised addresses: RFC 6531 local part, IDNA U-label domain, ASCII top-level domain; a local part that ends in a script written without spaces (Han, Kana, Thai, Lao, Khmer, Myanmar) takes the run before `@`, up to 64 characters) · `PhoneRecognizer` · `CreditCardRecognizer` (Luhn) · `IBANRecognizer` (MOD-97) · `IPAddressRecognizer` · `MACAddressRecognizer` · `URLRecognizer` · `CryptoRecognizer` (Bitcoin/Ethereum/Nano) · `SecretRecognizer` (API keys and tokens) · `DateTimeRecognizer` · `TimeOfDayRecognizer` · `WellKnownOrgRecognizer` (ORGANIZATION gazetteer) · `SocialHandleRecognizer` · `UsernameRecognizer` · `BICRecognizer` · `ISINRecognizer` · `UUIDRecognizer` *new* · `GeoCoordinatesRecognizer` *new* |
| English / US | `USSocialSecurityRecognizer` · `USPassportRecognizer` · `USBankRecognizer` · `USDriverLicenseRecognizer` · `USITINRecognizer` · `USZipRecognizer` · `MedicalLicenseRecognizer` · `USNPIRecognizer` (NPI, Luhn + context-gated) · `USDEARecognizer` (DEA, checksum) · `USMBIRecognizer` (Medicare MBI) · `ENAnomalyRecognizer` (clinical-context PERSON) · `ENOrganizationRecognizer` · `ENStreetRecognizer` · `ENPersonRecognizer` · `USABARoutingRecognizer` *new* · `USHealthInsuranceMemberIDRecognizer` *new* · `USPriorAuthorizationRecognizer` *new* · `USClaimNumberRecognizer` *new* · `USPrescriptionNumberRecognizer` *new* · `USReferralNumberRecognizer` *new* · `USProviderTaxIDRecognizer` *new* |
| United Kingdom | `UKNHSRecognizer` · `UKNINORecognizer` · `UKPostcodeRecognizer` *new* · `UKVehicleRegistrationRecognizer` *new* · `UKPassportRecognizer` *new* · `UKDrivingLicenceRecognizer` *new* |
| Canada | `CASINRecognizer` *new* · `CAPostalCodeRecognizer` *new* |
| Italy | `ITFiscalCodeRecognizer` · `ITDriverLicenseRecognizer` · `ITVATCodeRecognizer` · `ITPassportRecognizer` · `ITIdentityCardRecognizer` · `ITStreetRecognizer` |
| France | `FRStreetRecognizer` |
| Spain | `ESNIFRecognizer` · `ESNIERecognizer` · `ESStreetRecognizer` · `ESPassportRecognizer` *new* |
| Australia | `AUABNRecognizer` · `AUACNRecognizer` · `AUTFNRecognizer` · `AUMedicareRecognizer` |
| India | `INPANRecognizer` · `INAadhaarRecognizer` · `INVehicleRegistrationRecognizer` · `INVoterRecognizer` · `INPassportRecognizer` · `INGSTINRecognizer` *new* |
| Poland | `PLPESELRecognizer` |
| Singapore | `SGNRICRecognizer` · `SGUENRecognizer` |
| Finland | `FIPersonalIdentityCodeRecognizer` |
| Sweden | `SEPersonnummerRecognizer` *new* · `SEOrganisationsnummerRecognizer` *new* |
| Turkey | `TRNationalIDRecognizer` *new* · `TRLicensePlateRecognizer` *new* |
| Thailand | `THTNINRecognizer` *new* |
| Korea | `KRRRNRecognizer` · `KRBRNRecognizer` *new* · `KRFRNRecognizer` *new* · `KRDriverLicenseRecognizer` *new* · `KRPassportRecognizer` *new* |
| Nigeria | `NGNINRecognizer` *new* · `NGVehicleRegistrationRecognizer` *new* |
| Philippines | `PHPassportRecognizer` *new* · `PHTINRecognizer` *new* · `PHUMIDRecognizer` *new* |
| South Africa | `ZAIDNumberRecognizer` *new* · `ZAPassportRecognizer` *new* · `ZAIncomeTaxNumberRecognizer` *new* · `ZAVATNumberRecognizer` *new* · `ZADriverLicenseRecognizer` *new* · `ZACompanyRegistrationRecognizer` *new* · `ZATrafficRegisterNumberRecognizer` *new* · `ZALicensePlateRecognizer` *new* · `ZAPhoneRecognizer` *new* |
| Romania | `RomanianPhoneRecognizer` · `RomanianCNPRecognizer` · `RomanianVehicleRegRecognizer` · `RomanianTreasuryAccountRecognizer` · `RomanianStreetRecognizer` · `RomanianObservationRecognizer` |
| Germany (first-class) | `DEDateTimeRecognizer` · `DEDateContextRecognizer` · `DEPhoneRecognizer` · `DEPostalCodeRecognizer` · `DEStreetRecognizer` · `DEUnitRecognizer` · `DESteuerIDRecognizer` · `DEAgeRecognizer` · `DEPlaceRecognizer` · `DEClinicalIDRecognizer` (also `ID` for a number of at least seven digits after a `LANR`, `KVNR`, `BSNR`, `RVNR`, `Arztnummer` / `Arzt-Nr.` or `Betriebsstättennummer` / `Betriebsstätten-Nr.` label that fails its check digit) · `DEOrganizationRecognizer` · `DELegalFinanceOrgRecognizer` · `DEProfessionRecognizer` · `DEAnomalyRecognizer` (closed-vocab clinical anomaly → PERSON candidate) · `DEIDCardRecognizer` *new* · `DEPassportRecognizer` *new* · `DESocialSecurityRecognizer` *new* · `DEHealthInsuranceRecognizer` *new* · `DEVATIDRecognizer` *new* · `DELANRRecognizer` *new* · `DEBSNRRecognizer` *new* · `DETaxNumberRecognizer` *new* · `DEKFZRecognizer` *new* · `DEHandelsregisterRecognizer` *new* · `DEFuehrerscheinRecognizer` *new* |

Many of the older recognizers are language-gated (`SupportedLanguages()`), so
a request with `language: "de"` skips US-specific recognizers and vice versa.
Universal pattern recognizers (email, IBAN, etc.) run on every language. The
recognizers marked *new* run for every language, except the six US
healthcare ones, which run for `en`; instead of a language, a checksum or a
context word nearby decides whether they report.

## Country and generic recognizers added for Presidio parity

Entity types use Presidio's `supported_entity` names, so a client written
for Presidio gets the names it expects. Three recognizers reuse anonde's
generic types instead: UK and Canadian postcodes emit `POSTAL_CODE`, and South
African phone numbers emit `PHONE_NUMBER`.

Presidio ships every country recognizer in this table disabled by default;
anonde turns them all on. Most of them report only when one of their
context words is nearby, even when the number passes its checksum: a format
alone is ambiguous, one random number in ten or so passes a single check
digit, and for several (`TR_NATIONAL_ID`, `TH_TNIN`, `IN_GSTIN`, `KR_BRN`)
the check algorithm could not be confirmed from the issuing authority.
Four identifier types report without context: `DE_ID_CARD`
(10-character form with a valid check digit), `DE_SOCIAL_SECURITY`,
`DE_HEALTH_INSURANCE` and `ZA_ID_NUMBER`. So do a few specific forms: a
German passport number in a machine-readable zone line, `+27` / `0027`
South African phone numbers, the separator form of `SE_PERSONNUMMER` in a
Swedish (`sv`) request, and a Canadian postal code right after a province
symbol; and the two generic types, `UUID` and
`GEO_COORDINATES` (except a bare decimal pair). The "Context word" column
has each rule. Each recognizer's source file cites the specification its
format and checksum come from.

| Recognizer | Entity | Validation | Context word |
|---|---|---|---|
| `DEIDCardRecognizer` | `DE_ID_CARD` | ICAO 9303 check digit on the 10-character form | not needed when the check digit passes; other forms need a German document word (in a `de` request, an English one also counts) |
| `DEPassportRecognizer` | `DE_PASSPORT` | as the ID card, plus the passport MRZ line | as the ID card; a number is a passport when a passport word is nearer than an ID-card word |
| `DESocialSecurityRecognizer` | `DE_SOCIAL_SECURITY` | VKVV § 2 check digit | not needed |
| `DEHealthInsuranceRecognizer` | `DE_HEALTH_INSURANCE` | KVNR check digit | not needed |
| `DEVATIDRecognizer` | `DE_VAT_ID` | `DE` + 9 digits; the check digit only sets the score | required |
| `DELANRRecognizer` | `DE_LANR` | LANR check digit | required (a bare 9-digit number) |
| `DEBSNRRecognizer` | `DE_BSNR` | KV region code | required |
| `DETaxNumberRecognizer` | `DE_TAX_NUMBER` | ELSTER printed and 13-digit formats | required |
| `DEKFZRecognizer` | `DE_KFZ` | FZV plate format | required |
| `DEHandelsregisterRecognizer` | `DE_HANDELSREGISTER` | `HRA` / `HRB` + number | required |
| `DEFuehrerscheinRecognizer` | `DE_FUEHRERSCHEIN` | 11-character layout; the check digit raises the score | required |
| `UKPostcodeRecognizer` | `POSTAL_CODE` | UPU UK formats, upper case | an address or region word |
| `UKVehicleRegistrationRecognizer` | `UK_VEHICLE_REGISTRATION` | DVLA current and legacy formats | a vehicle or registration word |
| `UKPassportRecognizer` | `UK_PASSPORT` | 9 digits | a passport word |
| `UKDrivingLicenceRecognizer` | `UK_DRIVING_LICENCE` | DVLA 16-character layout, date fields checked | a licence word |
| `USABARoutingRecognizer` | `ABA_ROUTING_NUMBER` | Federal Reserve prefix ranges + check digit | a routing or ABA word |
| `USHealthInsuranceMemberIDRecognizer` | `US_HEALTH_INSURANCE_MEMBER_ID` | 6-20 characters | a member ID label, or a member or insurance word |
| `USPriorAuthorizationRecognizer` | `US_PRIOR_AUTHORIZATION_NUMBER` | digits, optional `PA-` prefix | a label, or the prefix and a cue word |
| `USClaimNumberRecognizer` | `US_CLAIM_NUMBER` | digits, optional `CLM-` prefix | a label, or the prefix and a cue word |
| `USPrescriptionNumberRecognizer` | `US_PRESCRIPTION_NUMBER` | digits, optional `RX-` prefix | a label, or the prefix and a cue word |
| `USReferralNumberRecognizer` | `US_REFERRAL_NUMBER` | digits, optional `REF-` / `INF-` prefix | a label, or the prefix and a cue word |
| `USProviderTaxIDRecognizer` | `US_PROVIDER_TAX_ID` | EIN format; without a label, a valid IRS prefix | a provider tax label, or a tax / TIN / EIN word |
| `CASINRecognizer` | `CA_SIN` | Luhn | required |
| `CAPostalCodeRecognizer` | `POSTAL_CODE` | Canada Post area letters | not needed right after a province symbol (`ON M5V 3L9`); otherwise a postal word |
| `SEPersonnummerRecognizer` | `SE_PERSONNUMMER` | Luhn + a real birth date | not needed for the separator form in a Swedish (`sv`) request; otherwise required |
| `SEOrganisationsnummerRecognizer` | `SE_ORGANISATIONSNUMMER` | Luhn | required |
| `TRNationalIDRecognizer` | `TR_NATIONAL_ID` | both check digits | required |
| `TRLicensePlateRecognizer` | `TR_LICENSE_PLATE` | province code + letter/digit groups | required |
| `THTNINRecognizer` | `TH_TNIN` | mod-11 check digit | required |
| `ESPassportRecognizer` | `ES_PASSPORT` | 3 letters + 6 digits (older: 2 + 6) | required |
| `INGSTINRecognizer` | `IN_GSTIN` | state code, PAN shape, check character | required |
| `KRBRNRecognizer` | `KR_BRN` | NTS number ranges; the check rule only sets the score | required |
| `KRFRNRecognizer` | `KR_FRN` | real birth date, foreigner gender digit | required |
| `KRDriverLicenseRecognizer` | `KR_DRIVER_LICENSE` | region code | required |
| `KRPassportRecognizer` | `KR_PASSPORT` | passport type letter + number | required |
| `NGNINRecognizer` | `NG_NIN` | 11 digits | required |
| `NGVehicleRegistrationRecognizer` | `NG_VEHICLE_REGISTRATION` | current and pre-2011 plate formats | required |
| `PHPassportRecognizer` | `PH_PASSPORT` | current and 2005-2016 formats | required |
| `PHTINRecognizer` | `PH_TIN` | 9 digits + optional branch code of 3 to 5 digits | required |
| `PHUMIDRecognizer` | `PH_UMID` | CRN format or 12 digits | required |
| `ZAIDNumberRecognizer` | `ZA_ID_NUMBER` | birth date, citizenship digit, Luhn | not needed |
| `ZAPassportRecognizer` | `ZA_PASSPORT` | type letter + 8 digits | required |
| `ZAIncomeTaxNumberRecognizer` | `ZA_INCOME_TAX_NUMBER` | leading digit + Luhn | required (a bare 10-digit number) |
| `ZAVATNumberRecognizer` | `ZA_VAT_NUMBER` | 10 digits starting with 4 | required |
| `ZADriverLicenseRecognizer` | `ZA_DRIVER_LICENSE` | 10-14 characters, at least one letter | required |
| `ZACompanyRegistrationRecognizer` | `ZA_COMPANY_REGISTRATION` | `YYYY/NNNNNN/NN` and older forms | required |
| `ZATrafficRegisterNumberRecognizer` | `ZA_TRAFFIC_REGISTER_NUMBER` | 13 digits that are not a valid ZA ID | required |
| `ZALicensePlateRecognizer` | `ZA_LICENSE_PLATE` | provincial formats | required |
| `ZAPhoneRecognizer` | `PHONE_NUMBER` | ICASA numbering plan | not needed for `+27` / `0027` numbers; national forms need a phone word |
| `UUIDRecognizer` | `UUID` | RFC 9562 version and variant digits; the nil and max UUIDs are not reported | not needed |
| `GeoCoordinatesRecognizer` | `GEO_COORDINATES` | WGS 84 ranges, five notations (decimal, hemisphere, DMS, `geo:` URI, keyed lat/lon) | only for a bare decimal pair; a pair right after a reported pair in a list (a track) shares its cue |

`UUID` and `GEO_COORDINATES` findings score `0.30`, the server's default
threshold, so a request with a higher threshold gets none. They never
displace another finding, whatever the threshold: where one overlaps
another finding, it keeps only the bytes no other finding covers. The
server reports UUIDs but leaves them in the text by default
([OPERATORS.md](OPERATORS.md#uuids-are-detect-only-on-the-server)).

A country recognizer in this table reports an ID it finds in a URL or
e-mail address on the ID's own span, whatever the request's entity list.
An ID from a recognizer that drops a candidate failing its checksum
(`DE_SOCIAL_SECURITY`, `DE_HEALTH_INSURANCE`, `DE_LANR`,
`ABA_ROUTING_NUMBER`, `CA_SIN`, `SE_PERSONNUMMER`,
`SE_ORGANISATIONSNUMMER`, `TR_NATIONAL_ID`, `TH_TNIN`, `IN_GSTIN`,
`ZA_ID_NUMBER` and `ZA_INCOME_TAX_NUMBER` here; the full list is
`validatedStructuredRecognizers`) wins over the `URL` or `EMAIL_ADDRESS`
finding whatever the scores, and the rest of the link comes back as `URL`
or `EMAIL_ADDRESS` findings
([ARCHITECTURE.md](ARCHITECTURE.md#conflict-resolution-the-non-obvious-part)),
so a link left as is (operator `Keep`) never shows the ID, and an
operator set for the ID's type, such as a mask, touches only the ID. Any
other ID in a link wins over it only where it scores higher: an e-mail
address scores `1.0`, a URL `0.6` (more next to a context word such as
"link"). Where it loses, the link's finding covers it, so the default
operators redact it with the link.

## NER backends

- **GLiNER** (in-process, production default): open-set NER trained for PII; ~280 MB ONNX, ~200 ms/doc on a single amd64 vCPU. Wins leak rate vs Presidio, OpenAI Privacy Filter, and patterns-only across every benched corpus.
- **Patterns-only** mode is fully supported (no model download, no CGO).

The GLiNER recognizers require the `-tags ner` build (CGO + libonnxruntime). See [DEPLOYMENT.md](DEPLOYMENT.md) for runtime requirements.

## Building a custom engine

```go
registry := analyzer.NewRecognizerRegistry()
registry.Add(recognizers.NewEmailRecognizer())
registry.Add(recognizers.NewCreditCardRecognizer())
// add your own; interface in analyzer/recognizer.go

engine := analyzer.NewAnalyzerEngine(registry)
```

## Writing a custom recognizer

Extensibility is the part Presidio gets right and we copied. A pattern
recognizer is a regex, a label, a language list, and an optional set of
context words that boost the score when they appear nearby. There are two
ways to add one.

### In-repo (joins every engine by default)

Drop the file into `analyzer/recognizers/` and add one line to `anonde.go`:

```go
// analyzer/recognizers/my_id.go
package recognizers

import "regexp"

var myIDRE = regexp.MustCompile(`\bMID-\d{6,10}\b`)

// NewMyIDRecognizer detects MY_ID entities.
func NewMyIDRecognizer() *PatternRecognizer {
	return NewPatternRecognizerWithContext(
		"MyIDRecognizer",
		[]string{"MY_ID"},
		[]string{"*"},                                // languages; "*" runs on all
		[]namedPattern{{re: myIDRE, score: 1.0}},
		[]string{"member id", "membership", "mid"},   // context boosts
	)
}
```

```go
// anonde.go — register inside patternRecognizers()
func patternRecognizers() []analyzer.EntityRecognizer {
	return []analyzer.EntityRecognizer{
		// Generic / international
		recognizers.NewEmailRecognizer(),
		recognizers.NewPhoneRecognizer(),
		// …
		recognizers.NewMyIDRecognizer(),   // ← add your recognizer here
	}
}
```

### As a library consumer (no fork)

Implement [`analyzer.EntityRecognizer`](../analyzer/recognizer.go) in your
own package and attach it to the engine's registry at startup — useful when
you `go get` anonde and don't want to maintain a fork:

```go
type MyIDRecognizer struct{ re *regexp.Regexp }

func (r *MyIDRecognizer) Name() string                 { return "MyIDRecognizer" }
func (r *MyIDRecognizer) SupportedEntities() []string  { return []string{"MY_ID"} }
func (r *MyIDRecognizer) SupportedLanguages() []string { return []string{"*"} }

func (r *MyIDRecognizer) Analyze(_ context.Context, text string, _ []string, _ string) ([]analyzer.RecognizerResult, error) {
	var out []analyzer.RecognizerResult
	for _, m := range r.re.FindAllStringIndex(text, -1) {
		out = append(out, analyzer.RecognizerResult{
			Start: m[0], End: m[1], Score: 1.0,
			EntityType: "MY_ID", RecognizerName: "MyIDRecognizer",
		})
	}
	return out, nil
}

engine := anonde.DefaultAnalyzerEngine()
engine.Registry.Add(&MyIDRecognizer{re: regexp.MustCompile(`\bMID-\d{6,10}\b`)})
```

Either path joins the parallel-dispatch pipeline and the conflict resolver
handles overlap with existing recognizers automatically; NER preferences
(PERSON / ORG / LOC / AGE / PROFESSION / NRP) and the full pipeline rules
live in [ARCHITECTURE.md](ARCHITECTURE.md).

`SupportedLanguages()` returning `"*"` lets the recognizer match any language. Model-backed recognizers (name suffix `NERRecognizer`, and the GLiNER pool wrappers) are skipped under `DisableNER`.
