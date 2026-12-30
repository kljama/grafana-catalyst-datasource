package backend

// Settings findings of the review of 1.4.0: wrong JSON types (R8), names in
// another case and credentials in the base URL (R9).

import (
	"errors"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

// Every setting that the plugin or the SDK reads. The SDK panics on a wrong type.
// A wrong type is an error for the strict settings and ignored for the others (N2).
func TestSec_R8_WrongTypeOfAnySettingIsAnError(t *testing.T) {
	names := []string{"httpHeaderName1", "httpHeaderName27"}
	for name := range settingKinds {
		names = append(names, name)
	}
	accepted := map[string]string{"true or false": `true`, "a number": `7`, "a text": `"Sesame"`, "": `"Sesame"`}
	for _, name := range names {
		for _, value := range []string{`{"a":1}`, `[]`, `"Sesame"`, `7`, `true`, `null`} {
			ok := value == `null` || value == accepted[settingKinds[name]] || !strictSettings[name]
			settings := `{"baseUrl":"https://cc","tlsAuth":true,"basicAuth":true,"sigV4Auth":true,"enableSecureSocksProxy":true,"` + name + `":` + value + `}`
			_, err := newInstance(t.Context(), backend.DataSourceInstanceSettings{UID: "u", JSONData: []byte(settings),
				DecryptedSecureJSONData: map[string]string{"apiToken": "t", "httpHeaderValue1": "v", "tlsCACert": "x"}})
			wrongType := err != nil && strings.Contains(err.Error(), "jsonData."+name) && strings.Contains(err.Error(), " must be ")
			if wrongType == ok {
				t.Errorf("%s = %s: error %v", name, value, err)
			}
			if err != nil && strings.Contains(err.Error(), "Sesame") {
				t.Errorf("%s: the error repeats the value: %v", name, err)
			}
		}
	}
	for _, all := range []string{`[]`, `"x"`, `7`} {
		if _, err := ParseInstanceSettings([]byte(all), nil); !errors.Is(err, errSettingsInvalid) {
			t.Errorf("settings %s: %v", all, err)
		}
	}
}

// Version 1.0.5 read only baseUrl and insecureSkipVerify, and a wrong type of the
// latter as false. What cannot weaken the security still works.
func TestSec_N2_SettingsThatVersion105Accepted(t *testing.T) {
	for _, extra := range []string{
		`"timeout":"30"`, `"timeout":""`, `"tlsSkipVerify":"true"`, `"basicAuth":"false"`, `"basicAuth":"true","basicAuthUser":12345`,
		`"tlsAuth":"false"`, `"tlsAuth":"true"`, `"enableSecureSocksProxy":"false"`, `"httpMaxIdleConns":"100"`, `"access":1`, `"httpHeaderName1":7`,
		`"insecureSkipVerify":"false"`, `"insecureSkipVerify":" False "`, `"insecureSkipVerify":""`, `"insecureSkipVerify":0`, `"insecureSkipVerify":"0"`,
		`"allowInsecureHttp":"false"`, `"tlsAuthWithCACert":"false"`,
	} {
		inst, err := newInstance(t.Context(), backend.DataSourceInstanceSettings{UID: "u", JSONData: []byte(`{"baseUrl":"https://cc",` + extra + `}`),
			DecryptedSecureJSONData: map[string]string{"apiToken": "t", "httpHeaderValue1": "v"}})
		if err != nil {
			t.Errorf("%s: %v", extra, err)
			continue
		}
		i := inst.(*dsInstance)
		if i.Settings.InsecureSkipVerify || i.Settings.AllowInsecureHTTP || i.transport.TLSClientConfig.InsecureSkipVerify {
			t.Errorf("%s: turned verification off or http on", extra)
		}
	}
	// Here the user believes that the setting is in effect.
	for _, name := range []string{"insecureSkipVerify", "allowInsecureHttp", "tlsAuthWithCACert"} {
		for _, value := range []string{`"true"`, `"TRUE"`, `"1"`, `1`, `"yes"`, `[]`, `{}`} {
			_, err := ParseInstanceSettings([]byte(`{"baseUrl":"https://cc","`+name+`":`+value+`}`), map[string]string{"tlsCACert": "x"})
			if err == nil || !strings.Contains(err.Error(), "jsonData."+name) {
				t.Errorf("%s = %s: error %v", name, value, err)
			}
		}
	}
	if _, err := ParseInstanceSettings([]byte(`{"baseUrl":"http://cc","allowInsecureHttp":"false"}`), nil); !errors.Is(err, errBaseURLHTTP) {
		t.Errorf("http with \"false\" in quotes: %v", err)
	}
}

// The log names an ignored setting, but not its value.
func TestSec_N2_IgnoredSettingIsLogged(t *testing.T) {
	l := secCaptureLogs(t)
	if _, err := ParseInstanceSettings([]byte(`{"baseUrl":"https://cc","timeout":"Sesame"}`), nil); err != nil {
		t.Fatal(err)
	}
	if l.find("jsonData.timeout") == "" || l.find("Sesame") != "" {
		t.Error("want a log line with the name of the setting and without its value")
	}
}

// Setting names are case-sensitive, as in the editor.
func TestSec_R9_SettingsInAnotherCaseHaveNoEffect(t *testing.T) {
	s, err := ParseInstanceSettings([]byte(`{"baseUrl":"https://cc","BASEURL":"https://evil","InsecureSkipVerify":true,"AllowInsecureHTTP":true}`), nil)
	if err != nil || s.BaseURL != "https://cc" || s.InsecureSkipVerify || s.AllowInsecureHTTP {
		t.Errorf("got %+v, %v", s, err)
	}
	if _, err := ParseInstanceSettings([]byte(`{"baseUrl":"http://cc","allowInsecureHttp":false,"ALLOWINSECUREHTTP":true}`), nil); !errors.Is(err, errBaseURLHTTP) {
		t.Errorf("http turned on by a second key: %v", err)
	}
}

// A password that starts with digits and then has "/", "?" or "#": Go reads the
// first part as host and port.
func TestSec_R9_UserinfoThatLooksLikeHostAndPort(t *testing.T) {
	at := string(rune(64))
	for _, base := range []string{"https://admin:12/3" + at + "h", "https://admin:44?x" + at + "h", "https://admin:44#x" + at + "h", "https://admin:/x" + at + "h"} {
		if _, err := ParseInstanceSettings([]byte(`{"baseUrl":"`+base+`"}`), nil); !errors.Is(err, errBaseURLUserinfo) {
			t.Errorf("%s: %v", base, err)
		}
	}
}
