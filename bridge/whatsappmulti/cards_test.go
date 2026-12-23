package bwhatsapp

import (
	"maps"
	"testing"

	"github.com/matterbridge-org/matterbridge/internal/archive"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

func interactive(title, body string, header *waE2E.InteractiveMessage_Header) *waE2E.InteractiveMessage {
	if header == nil {
		header = new(waE2E.InteractiveMessage_Header)
	}

	header.Title = &title

	return &waE2E.InteractiveMessage{Header: header, Body: &waE2E.InteractiveMessage_Body{Text: &body}}
}

func structured(params ...string) *waE2E.HighlyStructuredMessage {
	return &waE2E.HighlyStructuredMessage{ElementName: new("internal_name"), Params: params}
}

type cardCase struct {
	message                   *waE2E.Message
	kind, text, replyTo, file string
}

const (
	hydratedLines = "title\ncontent\nfooter\nquick\nopen\ncall"
	cardPollText  = "Poll: q"
)

var (
	cardReply    = newContextInfo("Q1", testPeer.String())
	cardImage    = &waE2E.ImageMessage{DirectPath: new("/i"), Mimetype: new("image/png")}
	cardVideo    = &waE2E.VideoMessage{DirectPath: new("/v"), Mimetype: new("video/mp4")}
	cardDocument = &waE2E.DocumentMessage{
		DirectPath: new("/d"), Mimetype: new("application/pdf"), FileName: new("a.pdf"), Caption: new("cap"),
	}
	cardPoll  = &waE2E.PollCreationMessage{Name: new("q"), ContextInfo: cardReply}
	cardPlace = &waE2E.LocationMessage{Name: new("place"), Address: new("street")}
)

func hydratedTemplate() *waE2E.TemplateMessage_HydratedFourRowTemplate {
	return &waE2E.TemplateMessage_HydratedFourRowTemplate{
		Title:               &waE2E.TemplateMessage_HydratedFourRowTemplate_HydratedTitleText{HydratedTitleText: "title"},
		HydratedContentText: new("content"), HydratedFooterText: new("footer"),
		HydratedButtons: []*waE2E.HydratedTemplateButton{
			{HydratedButton: &waE2E.HydratedTemplateButton_QuickReplyButton{
				QuickReplyButton: &waE2E.HydratedTemplateButton_HydratedQuickReplyButton{DisplayText: new("quick"), ID: new("id")},
			}},
			{HydratedButton: &waE2E.HydratedTemplateButton_UrlButton{
				UrlButton: &waE2E.HydratedTemplateButton_HydratedURLButton{DisplayText: new("open"), URL: new("https://example.com")},
			}},
			{HydratedButton: &waE2E.HydratedTemplateButton_CallButton{
				CallButton: &waE2E.HydratedTemplateButton_HydratedCallButton{DisplayText: new("call")},
			}},
		},
	}
}

func carouselMessage() *waE2E.InteractiveMessage {
	carousel := interactive("", "body", nil)
	carousel.Footer = &waE2E.InteractiveMessage_Footer{Text: new("footer")}
	carousel.ContextInfo = cardReply
	carousel.InteractiveMessage = &waE2E.InteractiveMessage_CarouselMessage_{CarouselMessage: &waE2E.InteractiveMessage_CarouselMessage{
		Cards: []*waE2E.InteractiveMessage{
			interactive("card 1", "one", &waE2E.InteractiveMessage_Header{Media: &waE2E.InteractiveMessage_Header_ImageMessage{ImageMessage: cardImage}}),
			interactive("card 2", "two", nil),
		},
	}}

	return carousel
}

func templateCards() map[string]cardCase {
	hydrated := hydratedTemplate()
	format := &waE2E.TemplateMessage_HydratedFourRowTemplate_{HydratedFourRowTemplate: hydrated}

	return map[string]cardCase{
		"template in hydrated field": {
			&waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: hydrated, ContextInfo: cardReply}},
			kindText, hydratedLines, "Q1", "",
		},
		"template in format": {
			&waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{Format: format}},
			kindText, hydratedLines, "", "",
		},
		"template in both is not repeated": {
			&waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{Format: format, HydratedTemplate: hydrated}},
			kindText, hydratedLines, "", "",
		},
		"template with image": {
			&waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
				Title:               &waE2E.TemplateMessage_HydratedFourRowTemplate_ImageMessage{ImageMessage: cardImage},
				HydratedContentText: new("content"),
			}}}, kindImage, "content", "", "/i",
		},
		"template to fill, with document": {
			&waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{Format: &waE2E.TemplateMessage_FourRowTemplate_{
				FourRowTemplate: &waE2E.TemplateMessage_FourRowTemplate{
					Title:   &waE2E.TemplateMessage_FourRowTemplate_DocumentMessage{DocumentMessage: cardDocument},
					Content: structured("value 1", "", "value 2"), Footer: &waE2E.HighlyStructuredMessage{
						HydratedHsm: &waE2E.TemplateMessage{HydratedTemplate: hydrated},
					},
				},
			}}}, kindDocument, "cap\nvalue 1\nvalue 2\n" + hydratedLines, "", "/d",
		},
		"interactive template with video": {
			&waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{Format: &waE2E.TemplateMessage_InteractiveMessageTemplate{
				InteractiveMessageTemplate: interactive("title", "body", &waE2E.InteractiveMessage_Header{
					Media: &waE2E.InteractiveMessage_Header_VideoMessage{VideoMessage: cardVideo},
				}),
			}}}, kindVideo, "title\nbody", "", "/v",
		},
	}
}

func buttonsAndListCards() map[string]cardCase {
	return map[string]cardCase{
		"buttons": {
			&waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
				Header:      &waE2E.ButtonsMessage_Text{Text: "title"},
				ContentText: new("content"), FooterText: new("footer"), ContextInfo: cardReply,
				Buttons: []*waE2E.ButtonsMessage_Button{{ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: new("yes")}}},
			}}, kindText, "title\ncontent\nfooter\nyes", "Q1", "",
		},
		"buttons with document": {
			&waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
				Header: &waE2E.ButtonsMessage_DocumentMessage{DocumentMessage: cardDocument}, ContentText: new("content"),
			}}, kindDocument, "cap\ncontent", "", "/d",
		},
		"buttons with place": {
			&waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
				Header: &waE2E.ButtonsMessage_LocationMessage{LocationMessage: cardPlace}, ContentText: new(" "),
			}}, kindText, "place\nstreet", "", "",
		},
		"list": {
			&waE2E.Message{ListMessage: &waE2E.ListMessage{
				Title: new("title"), Description: new("text"), ButtonText: new("choose"), FooterText: new("footer"), ContextInfo: cardReply,
				Sections: []*waE2E.ListMessage_Section{{Title: new("section"), Rows: []*waE2E.ListMessage_Row{
					{Title: new("row"), Description: new("detail"), RowID: new("id")},
				}}},
			}}, kindText, "title\ntext\nfooter\nchoose\nsection\nrow\ndetail", "Q1", "",
		},
	}
}

func interactiveCards() map[string]cardCase {
	return map[string]cardCase{
		"interactive": {
			&waE2E.Message{InteractiveMessage: interactive("title", "body", &waE2E.InteractiveMessage_Header{Subtitle: new("subtitle")})},
			kindText, "title\nsubtitle\nbody", "", "",
		},
		"interactive carousel": {
			&waE2E.Message{InteractiveMessage: carouselMessage()}, kindImage, "body\nfooter\ncard 1\none\ncard 2\ntwo", "Q1", "/i",
		},
	}
}

func replyCards() map[string]cardCase {
	return map[string]cardCase{
		"template reply": {
			&waE2E.Message{TemplateButtonReplyMessage: &waE2E.TemplateButtonReplyMessage{
				SelectedID: new("id"), SelectedDisplayText: new("quick"), ContextInfo: cardReply,
			}}, kindText, "quick", "Q1", "",
		},
		"buttons reply": {
			&waE2E.Message{ButtonsResponseMessage: &waE2E.ButtonsResponseMessage{
				Response:    &waE2E.ButtonsResponseMessage_SelectedDisplayText{SelectedDisplayText: "yes"},
				ContextInfo: cardReply,
			}}, kindText, "yes", "Q1", "",
		},
		"list reply": {
			&waE2E.Message{ListResponseMessage: &waE2E.ListResponseMessage{
				Title: new("row"), Description: new("detail"), ContextInfo: cardReply,
			}}, kindText, "row\ndetail", "Q1", "",
		},
		"interactive reply": {
			&waE2E.Message{InteractiveResponseMessage: &waE2E.InteractiveResponseMessage{
				Body: &waE2E.InteractiveResponseMessage_Body{Text: new("chosen")}, ContextInfo: cardReply,
			}}, kindText, "chosen", "Q1", "",
		},
	}
}

func otherCards() map[string]cardCase {
	return map[string]cardCase{
		"group invite": {
			&waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{
				GroupName: new("group"), Caption: new("join"), InviteCode: new("code"), ContextInfo: cardReply,
			}}, kindText, "group\njoin", "Q1", "",
		},
		"event": {
			&waE2E.Message{EventMessage: &waE2E.EventMessage{
				Name: new("party"), Description: new("bring food"), Location: cardPlace, ContextInfo: cardReply,
			}}, kindText, "party\nbring food\nplace\nstreet", "Q1", "",
		},
		"order": {
			&waE2E.Message{OrderMessage: &waE2E.OrderMessage{
				OrderTitle: new("order"), Message: new("two please"), Token: new("secret"), ContextInfo: cardReply,
			}}, kindText, "order\ntwo please", "Q1", "",
		},
		"product": {
			&waE2E.Message{ProductMessage: &waE2E.ProductMessage{
				Product: &waE2E.ProductMessage_ProductSnapshot{Title: new("chair"), Description: new("wooden")},
				Catalog: &waE2E.ProductMessage_CatalogSnapshot{Title: new("shop")},
				Body:    new("body"), Footer: new("footer"), ContextInfo: cardReply,
			}}, kindText, "chair\nwooden\nshop\nbody\nfooter", "Q1", "",
		},
		"poll 5":        {&waE2E.Message{PollCreationMessageV5: cardPoll}, kindPoll, cardPollText, "Q1", ""},
		"poll 6":        {&waE2E.Message{PollCreationMessageV6: cardPoll}, kindPoll, cardPollText, "Q1", ""},
		"instant image": {&waE2E.Message{InstantImageMessage: cardImage}, kindImage, "", "", "/i"},
		"instant video": {&waE2E.Message{InstantVideoMessage: &waE2E.VideoMessage{
			DirectPath: new("/v"), Mimetype: new("video/mp4"), Caption: new("cap"),
		}}, kindVideo, "cap", "", "/v"},
		"structured": {&waE2E.Message{HighlyStructuredMessage: &waE2E.HighlyStructuredMessage{HydratedHsm: &waE2E.TemplateMessage{
			HydratedTemplate: hydratedTemplate(),
		}}}, kindText, hydratedLines, "", ""},
		"comment": {&waE2E.Message{CommentMessage: &waE2E.CommentMessage{
			Message: ephemeral(textMessage("remark")), TargetMessageKey: newMessageKey("", "Q1", "", false),
		}}, kindText, "remark", "Q1", ""},
		"comment with a file": {&waE2E.Message{CommentMessage: &waE2E.CommentMessage{
			Message: ephemeral(&waE2E.Message{DocumentMessage: cardDocument}), TargetMessageKey: newMessageKey("", "Q1", "", false),
		}}, kindDocument, "cap", "Q1", "/d"},
		"album": {
			&waE2E.Message{AlbumMessage: &waE2E.AlbumMessage{ExpectedImageCount: new(uint32(2)), ContextInfo: cardReply}},
			kindOther, "", "Q1", "",
		},
		"nothing to read": {&waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{TemplateID: new("id")}}, kindOther, "", "", ""},
	}
}

// Every shape keeps its visible text, and the file of its header is the one that
// the media worker downloads.
func TestCardsKeepTextAndFile(t *testing.T) {
	cases := map[string]cardCase{}
	for _, group := range []map[string]cardCase{templateCards(), buttonsAndListCards(), interactiveCards(), replyCards(), otherCards()} {
		maps.Copy(cases, group)
	}

	require.Len(t, cases, 29)

	for name, test := range cases {
		change, err := archiveChange(liveEvent(testGroup, testPeer, "M1", ephemeral(test.message)), archive.SourceLive)
		require.NoError(t, err, name)
		require.Len(t, change.Messages, 1, name)

		got := change.Messages[0]
		assert.Equal(t, []string{test.kind, test.text, test.replyTo}, []string{got.Kind, got.Text, got.ReplyTo}, name)

		file := attachment([][]byte{got.Raw})
		if test.file == "" {
			assert.Nil(t, got.Media, name)
			assert.Nil(t, file, name)

			continue
		}

		if assert.NotNil(t, got.Media, name) && assert.NotNil(t, file, name) {
			assert.Equal(t, test.file, file.GetDirectPath(), name)
			assert.Equal(t, got.Media.MIME, map[string]string{"/i": "image/png", "/v": "video/mp4", "/d": "application/pdf"}[test.file], name)
			assert.Equal(t, test.kind == kindDocument, got.Media.Name == "a.pdf", name)
			assert.Equal(t, test.kind == kindVideo, got.Media.State == archive.MediaSkipped, name)
		}
	}
}
