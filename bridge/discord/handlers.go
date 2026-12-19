package bdiscord

import (
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/davecgh/go-spew/spew"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

// messageReactionAdd relays a Discord reaction to the gateway.
func (b *Bdiscord) messageReactionAdd(s *discordgo.Session, m *discordgo.MessageReactionAdd) {
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring messageReactionAdd because it originates from a different guild")
		return
	}

	// Do not relay our own reactions: they are the echo of a bridged one.
	if m.UserID == b.userID {
		return
	}

	rmsg := b.reactionMessage(m)
	if rmsg == nil {
		b.Log.Debugf("Ignoring reaction on unknown channel %s", m.ChannelID)
		return
	}

	b.Log.Debugf("<= Sending message from %s to gateway", b.Account)
	b.Log.Debugf("<= Message is %#v", rmsg)

	b.Remote <- *rmsg
}

// reactionMessage converts a Discord reaction into a gateway message, or nil
// when its channel is unknown.
func (b *Bdiscord) reactionMessage(m *discordgo.MessageReactionAdd) *config.Message {
	channel := b.getChannelName(m.ChannelID)
	if channel == "" {
		return nil
	}

	rmsg := &config.Message{
		Account:   b.Account,
		Channel:   channel,
		Event:     config.EventReaction,
		ParentID:  m.MessageID,
		Reactions: []string{discordEmojiName(m.Emoji)},
		UserID:    m.UserID,
	}

	if m.Member != nil && m.Member.User != nil {
		rmsg.Username = m.Member.Nick
		if rmsg.Username == "" {
			rmsg.Username = getGlobalNick(m.Member.User)
		}
	}

	if rmsg.Username == "" {
		rmsg.Username = m.UserID
	}

	return rmsg
}

// discordEmojiName returns the emoji name a bridge can relay. Custom guild
// emojis have no portable representation, so they become a neutral square.
func discordEmojiName(e discordgo.Emoji) string {
	if e.ID != "" || e.Name == "" {
		return "⬛"
	}

	return e.Name
}

func (b *Bdiscord) messageDelete(s *discordgo.Session, m *discordgo.MessageDelete) { //nolint:unparam
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring messageDelete because it originates from a different guild")
		return
	}
	rmsg := config.Message{Account: b.Account, ID: m.ID, Event: config.EventMsgDelete, Text: config.EventMsgDelete}
	rmsg.Channel = b.getChannelName(m.ChannelID)

	b.Log.Debugf("<= Sending message from %s to gateway", b.Account)
	b.Log.Debugf("<= Message is %#v", rmsg)
	b.Remote <- rmsg
}

// TODO(qaisjp): if other bridges support bulk deletions, it could be fanned out centrally
func (b *Bdiscord) messageDeleteBulk(s *discordgo.Session, m *discordgo.MessageDeleteBulk) { //nolint:unparam
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring messageDeleteBulk because it originates from a different guild")
		return
	}
	for _, msgID := range m.Messages {
		rmsg := config.Message{
			Account: b.Account,
			ID:      msgID,
			Event:   config.EventMsgDelete,
			Text:    config.EventMsgDelete,
			Channel: b.getChannelName(m.ChannelID),
		}

		b.Log.Debugf("<= Sending message from %s to gateway", b.Account)
		b.Log.Debugf("<= Message is %#v", rmsg)
		b.Remote <- rmsg
	}
}

func (b *Bdiscord) messageEvent(s *discordgo.Session, m *discordgo.Event) {
	b.Log.Debug(spew.Sdump(m.Struct))
}

func (b *Bdiscord) messageTyping(s *discordgo.Session, m *discordgo.TypingStart) {
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring messageTyping because it originates from a different guild")
		return
	}
	if !b.GetBool("ShowUserTyping") {
		return
	}

	// Ignore our own typing messages
	if m.UserID == b.userID {
		return
	}

	rmsg := config.Message{Account: b.Account, Event: config.EventUserTyping}
	rmsg.Channel = b.getChannelName(m.ChannelID)
	b.Remote <- rmsg
}

func (b *Bdiscord) messageUpdate(s *discordgo.Session, m *discordgo.MessageUpdate) { //nolint:unparam
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring messageUpdate because it originates from a different guild")
		return
	}
	if b.GetBool("EditDisable") {
		return
	}
	// only when message is actually edited
	if m.EditedTimestamp != nil {
		// message must have been edited within EditMaxDays
		// (there is a discord glitch where old message edits get sent without user interaction)
		if b.GetInt("EditMaxDays") != 0 && time.Since(*m.EditedTimestamp) >= time.Duration(b.GetInt("EditMaxDays"))*24*time.Hour {
			return
		}

		b.Log.Debugf("Sending edit message")
		m.Content += b.GetString("EditSuffix")
		b.handleMessageCreate(s, &discordgo.MessageCreate{Message: m.Message}, config.EventMsgEdit)
	}
}

func (b *Bdiscord) handleQuote(s *discordgo.Session, m *discordgo.Message, msg string) string {
	if b.GetBool("QuoteDisable") {
		return msg
	}
	if m.MessageReference == nil {
		return msg
	}
	refMsgRef := m.MessageReference
	refMsg, err := s.ChannelMessage(refMsgRef.ChannelID, refMsgRef.MessageID)
	if err != nil {
		b.Log.Errorf("Error getting quoted message %s:%s: %s", refMsgRef.ChannelID, refMsgRef.MessageID, err)
		return msg
	}

	quoteMessage := refMsg.Content
	quoteNick := refMsg.Author.Username
	fromWebhook := m.WebhookID != ""
	if !fromWebhook && b.GetBool("UseDiscriminator") {
		quoteNick += "#" + refMsg.Author.Discriminator
	}

	format := b.GetString("quoteformat")
	if format == "" {
		format = "{MESSAGE} (re @{QUOTENICK}: {QUOTEMESSAGE})"
	}
	quoteMessagelength := len([]rune(quoteMessage))
	if b.GetInt("QuoteLengthLimit") != 0 && quoteMessagelength >= b.GetInt("QuoteLengthLimit") {
		runes := []rune(quoteMessage)
		quoteMessage = string(runes[0:b.GetInt("QuoteLengthLimit")])
		if quoteMessagelength > b.GetInt("QuoteLengthLimit") {
			quoteMessage += "..."
		}
	}
	format = strings.ReplaceAll(format, "{MESSAGE}", m.Content)
	format = strings.ReplaceAll(format, "{QUOTENICK}", quoteNick)
	format = strings.ReplaceAll(format, "{QUOTEMESSAGE}", quoteMessage)
	return format
}

func (b *Bdiscord) messageCreate(s *discordgo.Session, m *discordgo.MessageCreate) { //nolint:unparam
	b.handleMessageCreate(s, m, "")
}

// handleMessageCreate relays a Discord message to the gateway. event is ""
// for a new message or config.EventMsgEdit for an edit of message m.ID.
func (b *Bdiscord) handleMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate, event string) {
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring messageCreate because it originates from a different guild")
		return
	}

	rmsg, ok := b.newMessage(s, m, event)
	if !ok {
		return
	}

	// if no attachments, send the message as-is. An edit replaces the text of
	// an existing message, so it never relays attachments.
	if len(m.Attachments) == 0 || event != "" {
		b.Log.Debugf("<= Sending message from %s on %s to gateway", m.Author.Username, b.Account)
		b.Log.Debugf("<= Message is %#v", rmsg)

		b.Remote <- rmsg

		return
	}

	// We process attachments last, after all pre-processing is done
	b.relayAttachments(m, rmsg)
}

// newMessage preprocesses m into a gateway message. ok is false when the
// message must be dropped.
func (b *Bdiscord) newMessage(s *discordgo.Session, m *discordgo.MessageCreate, event string) (config.Message, bool) {
	// not relay our own messages
	if m.Author.Username == b.nick {
		return config.Message{}, false
	}
	// if using webhooks, do not relay if it's ours
	if m.Author.Bot && b.transmitter.HasWebhook(m.Author.ID) {
		return config.Message{}, false
	}

	rmsg := config.Message{Account: b.Account, Avatar: "https://cdn.discordapp.com/avatars/" + m.Author.ID + "/" + m.Author.Avatar + ".jpg", UserID: "@" + m.Author.Username, ID: m.ID, Event: event, Extra: make(map[string][]any)} // here we use .jpg over .webp for wider support across bridges and clients in general. discord automatically converts as needed anyhow.

	b.Log.Debugf("== Receiving event %#v", m.Message)

	if m.Content != "" {
		m.Message.Content = b.replaceChannelMentions(m.Message.Content)

		var err error

		rmsg.Text, err = m.ContentWithMoreMentionsReplaced(b.c)
		if err != nil {
			b.Log.Errorf("ContentWithMoreMentionsReplaced failed: %s", err)
			rmsg.Text = m.ContentWithMentionsReplaced()
		}
	}

	// set channel name
	rmsg.Channel = b.getChannelName(m.ChannelID)
	rmsg.Username = b.messageUsername(m)

	// if we have embedded content add it to text
	rmsg.Text += b.embeds(m)

	// do we have a /me action
	var action bool

	rmsg.Text, action = b.replaceAction(rmsg.Text)
	if action && event == "" {
		rmsg.Event = config.EventUserAction
	}

	// Replace emotes
	rmsg.Text = replaceEmotes(rmsg.Text)

	// Handle Reply thread
	rmsg.Text = b.handleQuote(s, m.Message, rmsg.Text)

	// Add our parent id if it exists, and if it's not referring to a message in another channel.
	// An edit targets the message in rmsg.ID, never a thread.
	if ref := m.MessageReference; event == "" && ref != nil && ref.ChannelID == m.ChannelID {
		rmsg.ParentID = ref.MessageID
	}

	// no empty messages
	if rmsg.Text == "" && len(m.Attachments) == 0 {
		return config.Message{}, false
	}

	return rmsg, true
}

// embeds returns the text of the embedded content of m, when shown.
func (b *Bdiscord) embeds(m *discordgo.MessageCreate) string {
	if !b.GetBool("ShowEmbeds") || m.Embeds == nil {
		return ""
	}

	var text strings.Builder
	for _, embed := range m.Embeds {
		text.WriteString(b.handleEmbed(embed))
	}

	return text.String()
}

// messageUsername returns the name to relay for m: the guild nick when nick
// mapping is enabled, or the Discord username.
func (b *Bdiscord) messageUsername(m *discordgo.MessageCreate) string {
	fromWebhook := m.WebhookID != ""
	if !fromWebhook && !b.GetBool("UseUserName") {
		return b.getNick(m.Author, m.GuildID)
	}

	username := m.Author.Username
	if !fromWebhook && b.GetBool("UseDiscriminator") {
		username += "#" + m.Author.Discriminator
	}

	return username
}

// relayAttachments downloads the attachments of m in the background and
// relays rmsg once they are added.
func (b *Bdiscord) relayAttachments(m *discordgo.MessageCreate, rmsg config.Message) {
	// Perform the operations in the background, so we can process other
	// messages while we download the attachments.
	go func() {
		count := 0
		for _, attach := range m.Attachments {
			// The URL isn't technically private, but it's short-lived so we
			// strip it so other networks don't rely on it (attachment passed as bytes).
			err := b.AddAttachmentFromProtectedURL(&rmsg, attach.Filename, attach.ID, "", attach.URL)
			if err != nil {
				b.Log.WithError(err).Warnf("Failed to download attachment %s", attach.Filename)
				continue
			}

			count += 1
		}

		if rmsg.Text == "" && count == 0 {
			b.Log.Warnf("Skipping message because there is no text and file uploads all failed")
			return
		}

		b.Log.Debugf("<= Sending message attachments from %s on %s to gateway", m.Author.Username, b.Account)
		b.Log.Debugf("<= Message is %#v", rmsg)

		b.Remote <- rmsg
	}()
}

func (b *Bdiscord) memberUpdate(s *discordgo.Session, m *discordgo.GuildMemberUpdate) {
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring memberUpdate because it originates from a different guild")
		return
	}
	if m.Member == nil {
		b.Log.Warnf("Received member update with no member information: %#v", m)
	}

	b.membersMutex.Lock()
	defer b.membersMutex.Unlock()

	if currMember, ok := b.userMemberMap[m.Member.User.ID]; ok {
		b.Log.Debugf(
			"%s: memberupdate: user %s (nick %s) changes nick to %s",
			b.Account,
			m.Member.User.Username,
			b.userMemberMap[m.Member.User.ID].Nick,
			m.Member.Nick,
		)
		delete(b.nickMemberMap, currMember.User.Username)
		delete(b.nickMemberMap, currMember.Nick)
		delete(b.userMemberMap, m.Member.User.ID)
	}
	b.userMemberMap[m.Member.User.ID] = m.Member
	b.nickMemberMap[m.Member.User.Username] = m.Member
	if m.Member.Nick != "" {
		b.nickMemberMap[m.Member.Nick] = m.Member
	}
}

func (b *Bdiscord) memberAdd(s *discordgo.Session, m *discordgo.GuildMemberAdd) {
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring memberAdd because it originates from a different guild")
		return
	}
	if b.GetBool("nosendjoinpart") {
		return
	}
	if m.Member == nil {
		b.Log.Warnf("Received member update with no member information: %#v", m)
		return
	}
	username := m.Member.User.Username
	if m.Member.Nick != "" {
		username = m.Member.Nick
	}

	rmsg := config.Message{
		Account:  b.Account,
		Event:    config.EventJoin,
		Username: "system",
		Text:     username + " joins",
	}
	b.Log.Debugf("<= Sending message from %s to gateway", b.Account)
	b.Log.Debugf("<= Message is %#v", rmsg)
	b.Remote <- rmsg
}

func (b *Bdiscord) memberRemove(s *discordgo.Session, m *discordgo.GuildMemberRemove) {
	if m.GuildID != b.guildID {
		b.Log.Debugf("Ignoring memberRemove because it originates from a different guild")
		return
	}
	if b.GetBool("nosendjoinpart") {
		return
	}
	if m.Member == nil {
		b.Log.Warnf("Received member update with no member information: %#v", m)
		return
	}
	username := m.Member.User.Username
	if m.Member.Nick != "" {
		username = m.Member.Nick
	}

	rmsg := config.Message{
		Account:  b.Account,
		Event:    config.EventLeave,
		Username: "system",
		Text:     username + " leaves",
	}
	b.Log.Debugf("<= Sending message from %s to gateway", b.Account)
	b.Log.Debugf("<= Message is %#v", rmsg)
	b.Remote <- rmsg
}

func (b *Bdiscord) handleEmbed(embed *discordgo.MessageEmbed) string {
	var result string

	result = b.GetString("EmbedFormat")

	if result == "" {
		result = " embed: {TITLE} - {DESCRIPTION} - {URL}"
	}

	result = strings.ReplaceAll(result, "{URL}", embed.URL)
	result = strings.ReplaceAll(result, "{TITLE}", embed.Title)
	result = strings.ReplaceAll(result, "{DESCRIPTION}", embed.Description)
	result = strings.ReplaceAll(result, "{TIME}", embed.Timestamp)

	if embed.Footer != nil {
		result = strings.ReplaceAll(result, "{FOOTER}", embed.Footer.Text)
	} else {
		result = strings.ReplaceAll(result, "{FOOTER}", "")
	}

	if embed.Image != nil {
		result = strings.ReplaceAll(result, "{IMAGE}", embed.Image.URL)
	} else {
		result = strings.ReplaceAll(result, "{IMAGE}", "")
	}

	if embed.Thumbnail != nil {
		result = strings.ReplaceAll(result, "{THUMBNAIL}", embed.Thumbnail.URL)
	} else {
		result = strings.ReplaceAll(result, "{THUMBNAIL}", "")
	}

	if embed.Video != nil {
		result = strings.ReplaceAll(result, "{VIDEO}", embed.Video.URL)
	} else {
		result = strings.ReplaceAll(result, "{VIDEO}", "")
	}

	if embed.Provider != nil {
		result = strings.ReplaceAll(result, "{PROVIDER}", embed.Provider.URL)
	} else {
		result = strings.ReplaceAll(result, "{PROVIDER}", "")
	}

	if embed.Author != nil {
		result = strings.ReplaceAll(result, "{AUTHOR}", embed.Author.Name)
		result = strings.ReplaceAll(result, "{AUTHORURL}", embed.Author.URL)
	} else {
		result = strings.ReplaceAll(result, "{AUTHOR}", "")
		result = strings.ReplaceAll(result, "{AUTHORURL}", "")
	}

	if result != "" {
		result += "\n"
	}

	return result
}
