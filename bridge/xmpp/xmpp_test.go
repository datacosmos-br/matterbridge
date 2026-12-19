package bxmpp

import (
	"encoding/xml"
	"testing"

	"github.com/xmppo/go-xmpp"
)

func TestIsEncryptedRecognisesEveryOMEMONamespace(t *testing.T) {
	for _, space := range []string{
		"eu.siacs.conversations.axolotl",
		"urn:xmpp:omemo:1",
		"urn:xmpp:omemo:2",
	} {
		msg := xmpp.Chat{OtherElem: []xmpp.XMLElement{{XMLName: xml.Name{Space: space, Local: "encrypted"}}}}
		if !isEncrypted(msg) {
			t.Errorf("an OMEMO message in %s is not recognised as encrypted", space)
		}
	}
}
