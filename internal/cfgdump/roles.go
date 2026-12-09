package cfgdump

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// RoleRight описывает права и ограничения RLS одной роли на один объект метаданных.
type RoleRight struct {
	Object    string   `json:"object"`               // Документ.ПеремещениеТоваров (русский ключ)
	RawObject string   `json:"raw_object,omitempty"` // Document.ПеремещениеТоваров
	SetForNew bool     `json:"set_for_new,omitempty"`
	Rights    []string `json:"rights,omitempty"` // Read, Insert, Update, Posting...
	Denied    []string `json:"denied,omitempty"` // явно запрещённые права (value=false)
	RLS       []string `json:"rls,omitempty"`    // условия restrictionByCondition
}

// РазобратьПраваРоли читает Roles/<Имя>/Ext/Rights.xml и возвращает список прав по объектам.
func РазобратьПраваРоли(файлОбъекта, основаРоли string) []RoleRight {
	путь := filepath.Join(filepath.Dir(файлОбъекта), основаРоли, "Ext", "Rights.xml")
	данные, err := os.ReadFile(путь)
	if err != nil {
		return nil
	}
	return РазобратьRightsXML(данные)
}

// РазобратьRightsXML разбирает XML-поток Rights.xml роли 1С.
func РазобратьRightsXML(data []byte) []RoleRight {
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	var stack []string
	var buf strings.Builder

	setForNew := false
	inObject := false
	inRight := false
	inRestriction := false

	var curObj string
	var curRightName, curRightVal string
	var curCond string
	var curFields []string

	var curAllow, curDeny, curRLS []string
	var out []RoleRight

	сброситьОграничение := func() {
		if cond := strings.TrimSpace(curCond); cond != "" {
			prefix := curRightName
			if prefix == "" {
				prefix = "RLS"
			}
			entry := prefix + ": " + cond
			if len(curFields) > 0 {
				entry = fmt.Sprintf("%s [%s]: %s", prefix, strings.Join(curFields, ","), cond)
			}
			curRLS = append(curRLS, entry)
		}
		curCond = ""
		curFields = nil
	}

	сброситьПраво := func() {
		if curRightName != "" {
			switch strings.ToLower(strings.TrimSpace(curRightVal)) {
			case "true":
				curAllow = append(curAllow, curRightName)
			case "false":
				curDeny = append(curDeny, curRightName)
			}
		}
		curRightName = ""
		curRightVal = ""
	}

	сброситьОбъект := func() {
		if curObj != "" && (len(curAllow) > 0 || len(curDeny) > 0 || len(curRLS) > 0) {
			out = append(out, RoleRight{
				Object:    перевестиПравоОбъекта(curObj),
				RawObject: curObj,
				SetForNew: setForNew,
				Rights:    curAllow,
				Denied:    curDeny,
				RLS:       curRLS,
			})
		}
		curObj = ""
		curAllow = nil
		curDeny = nil
		curRLS = nil
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF || err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name.Local)
			buf.Reset()
			switch t.Name.Local {
			case "object":
				inObject = true
				curObj = ""
				curAllow = nil
				curDeny = nil
				curRLS = nil
			case "right":
				if inObject {
					inRight = true
					curRightName = ""
					curRightVal = ""
				}
			case "restrictionByCondition":
				if inRight {
					inRestriction = true
					curCond = ""
					curFields = nil
				}
			}

		case xml.CharData:
			buf.Write(t)

		case xml.EndElement:
			txt := strings.TrimSpace(buf.String())
			buf.Reset()
			top := ""
			if len(stack) > 0 {
				top = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}

			switch top {
			case "setForNewObjects":
				setForNew = strings.EqualFold(txt, "true")
			case "name":
				if parent == "object" && inObject {
					curObj = txt
				} else if parent == "right" && inRight {
					curRightName = txt
				}
			case "value":
				if parent == "right" && inRight {
					curRightVal = txt
				}
			case "field":
				if inRestriction && txt != "" {
					curFields = append(curFields, txt)
				}
			case "condition":
				if inRestriction && txt != "" {
					curCond = txt
				}
			case "restrictionByCondition":
				сброситьОграничение()
				inRestriction = false
			case "right":
				сброситьПраво()
				inRight = false
			case "object":
				сброситьОбъект()
				inObject = false
			}
		}
	}
	return out
}

// перевестиПравоОбъекта переводит "Document.ПеремещениеТоваров" (или дочерний реквизит
// "Document.Заказ.Attribute.Сумма") в русский ключ верхнего уровня.
func перевестиПравоОбъекта(raw string) string {
	parts := strings.Split(raw, ".")
	if len(parts) < 2 {
		return РусскийКлюч(raw)
	}
	base := РусскийКлюч(parts[0] + "." + parts[1])
	if len(parts) == 2 {
		return base
	}
	return base + "." + strings.Join(parts[2:], ".")
}
