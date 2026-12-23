package bwhatsapp

import (
	"slices"
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

// fileHeader is what can show an image, a video or a document: a message itself,
// or the header of a template, of a buttons or of an interactive message.
type fileHeader interface {
	GetImageMessage() *waE2E.ImageMessage
	GetVideoMessage() *waE2E.VideoMessage
	GetDocumentMessage() *waE2E.DocumentMessage
	GetLocationMessage() *waE2E.LocationMessage
}

// fileHeaders returns every place of msg where a file can be, msg itself first.
func fileHeaders(msg *waE2E.Message) []fileHeader {
	headers := []fileHeader{msg, instantHeader(msg), msg.GetButtonsMessage()}

	for _, template := range []*waE2E.TemplateMessage{msg.GetTemplateMessage(), msg.GetHighlyStructuredMessage().GetHydratedHsm()} {
		headers = append(headers, template.GetHydratedFourRowTemplate(), template.GetHydratedTemplate(), template.GetFourRowTemplate())
		headers = append(headers, interactiveHeaders(template.GetInteractiveMessageTemplate())...)
	}

	return append(headers, interactiveHeaders(msg.GetInteractiveMessage())...)
}

// instantHeader returns the image or video that msg shows at once, as a common one.
func instantHeader(msg *waE2E.Message) fileHeader {
	return &waE2E.Message{ImageMessage: msg.GetInstantImageMessage(), VideoMessage: msg.GetInstantVideoMessage()} //nolint:exhaustruct_v5
}

func interactiveHeaders(msg *waE2E.InteractiveMessage) []fileHeader {
	headers := []fileHeader{msg.GetHeader()}

	for _, card := range msg.GetCarouselMessage().GetCards() {
		headers = append(headers, interactiveHeaders(card)...)
	}

	return headers
}

// joinText joins the parts that have something to read, one per line.
func joinText(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool {
		return strings.TrimSpace(part) == ""
	}), "\n")
}

func captionText(header fileHeader) string {
	return joinText(
		header.GetImageMessage().GetCaption(),
		header.GetVideoMessage().GetCaption(),
		header.GetDocumentMessage().GetCaption(),
	)
}

func headerText(header fileHeader) string {
	return joinText(captionText(header), placeText(header.GetLocationMessage()))
}

func placeText(place *waE2E.LocationMessage) string {
	return joinText(place.GetName(), place.GetAddress())
}

// cardText returns the text shown by a business message, by the reply to one, by
// an invite or by an event. Button labels are text; their targets are not.
func cardText(msg *waE2E.Message) string {
	list := msg.GetListResponseMessage()
	invite := msg.GetGroupInviteMessage()
	event := msg.GetEventMessage()
	order := msg.GetOrderMessage()

	return joinText(
		templateText(msg.GetTemplateMessage()),
		structuredText(msg.GetHighlyStructuredMessage()),
		buttonsText(msg.GetButtonsMessage()),
		listText(msg.GetListMessage()),
		interactiveText(msg.GetInteractiveMessage()),
		productText(msg.GetProductMessage()),
		msg.GetTemplateButtonReplyMessage().GetSelectedDisplayText(),
		msg.GetButtonsResponseMessage().GetSelectedDisplayText(),
		list.GetTitle(), list.GetDescription(),
		msg.GetInteractiveResponseMessage().GetBody().GetText(),
		invite.GetGroupName(), invite.GetCaption(),
		event.GetName(), event.GetDescription(), placeText(event.GetLocation()),
		order.GetOrderTitle(), order.GetMessage(),
	)
}

// templateText joins the forms of a template, which often repeat each other.
func templateText(template *waE2E.TemplateMessage) string {
	var forms []string

	for _, form := range []string{
		hydratedText(template.GetHydratedFourRowTemplate()),
		hydratedText(template.GetHydratedTemplate()),
		fourRowText(template.GetFourRowTemplate()),
		interactiveText(template.GetInteractiveMessageTemplate()),
	} {
		if !slices.Contains(forms, form) {
			forms = append(forms, form)
		}
	}

	return joinText(forms...)
}

func hydratedText(template *waE2E.TemplateMessage_HydratedFourRowTemplate) string {
	parts := []string{
		headerText(template), template.GetHydratedTitleText(),
		template.GetHydratedContentText(), template.GetHydratedFooterText(),
	}

	for _, button := range template.GetHydratedButtons() {
		parts = append(parts,
			button.GetQuickReplyButton().GetDisplayText(),
			button.GetUrlButton().GetDisplayText(),
			button.GetCallButton().GetDisplayText(),
		)
	}

	return joinText(parts...)
}

func fourRowText(template *waE2E.TemplateMessage_FourRowTemplate) string {
	parts := []string{
		headerText(template), structuredText(template.GetHighlyStructuredMessage()),
		structuredText(template.GetContent()), structuredText(template.GetFooter()),
	}

	for _, button := range template.GetButtons() {
		parts = append(parts,
			structuredText(button.GetQuickReplyButton().GetDisplayText()),
			structuredText(button.GetUrlButton().GetDisplayText()),
			structuredText(button.GetCallButton().GetDisplayText()),
		)
	}

	return joinText(parts...)
}

// structuredText returns the rendered text, or else the values that fill the
// template: its own words are on the server.
func structuredText(msg *waE2E.HighlyStructuredMessage) string {
	if msg == nil {
		return ""
	}

	if text := templateText(msg.GetHydratedHsm()); text != "" {
		return text
	}

	parts := slices.Clone(msg.GetParams())
	for _, param := range msg.GetLocalizableParams() {
		parts = append(parts, param.GetDefault())
	}

	return joinText(parts...)
}

func buttonsText(msg *waE2E.ButtonsMessage) string {
	parts := []string{headerText(msg), msg.GetText(), msg.GetContentText(), msg.GetFooterText()}

	for _, button := range msg.GetButtons() {
		parts = append(parts, button.GetButtonText().GetDisplayText())
	}

	return joinText(parts...)
}

func listText(msg *waE2E.ListMessage) string {
	parts := []string{msg.GetTitle(), msg.GetDescription(), msg.GetFooterText(), msg.GetButtonText()}

	for _, section := range msg.GetSections() {
		parts = append(parts, section.GetTitle())

		for _, row := range section.GetRows() {
			parts = append(parts, row.GetTitle(), row.GetDescription())
		}
	}

	for _, section := range msg.GetProductListInfo().GetProductSections() {
		parts = append(parts, section.GetTitle())
	}

	return joinText(parts...)
}

func interactiveText(msg *waE2E.InteractiveMessage) string {
	header := msg.GetHeader()
	parts := []string{
		headerText(header), productText(header.GetProductMessage()), header.GetTitle(), header.GetSubtitle(),
		msg.GetBody().GetText(), msg.GetFooter().GetText(),
	}

	for _, card := range msg.GetCarouselMessage().GetCards() {
		parts = append(parts, interactiveText(card))
	}

	return joinText(parts...)
}

func productText(msg *waE2E.ProductMessage) string {
	product, catalog := msg.GetProduct(), msg.GetCatalog()

	return joinText(
		product.GetTitle(), product.GetDescription(), catalog.GetTitle(), catalog.GetDescription(),
		msg.GetBody(), msg.GetFooter(),
	)
}
