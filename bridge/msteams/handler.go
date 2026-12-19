package bmsteams

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"

	msgraph "github.com/yaegashi/msgraph.go/beta"
)

// Errors of the file relay.
var (
	errNoDriveReference = errors.New("files folder has no drive reference")
	errNoUploadMetadata = errors.New("uploaded file has no webDavUrl/eTag")
	errNoFileAttached   = errors.New("no file could be attached")
	errNoMessageID      = errors.New("created message has no ID")
	errUploadStatus     = errors.New("upload returned a failing status")
)

// sendFiles uploads the files of msg to the channel files folder and posts
// one message referencing them. It returns the created message ID.
func (b *Bmsteams) sendFiles(msg config.Message) (string, error) {
	teamID := b.GetString("TeamID")

	folder, err := b.gc.Teams().ID(teamID).Channels().ID(msg.Channel).FilesFolder().Request().Get(b.ctx)
	if err != nil {
		return "", fmt.Errorf("get files folder of %s: %w", msg.Channel, err)
	}

	if folder.ParentReference == nil || folder.ParentReference.DriveID == nil || folder.ID == nil {
		return "", fmt.Errorf("%w: channel %s", errNoDriveReference, msg.Channel)
	}

	drive := b.gc.Drives().ID(*folder.ParentReference.DriveID).Items().ID(*folder.ID)

	var text strings.Builder

	text.WriteString(msg.Username)
	text.WriteString(msg.Text)

	attachments := make([]msgraph.ChatMessageAttachment, 0, len(msg.Extra["file"]))

	for _, f := range msg.Extra["file"] {
		fi, ok := f.(config.FileInfo)
		if !ok || fi.Data == nil {
			b.Log.Warnf("Skipping file %#v: no data", f)
			continue
		}

		attachment, err := b.attachFile(drive, fi)
		if err != nil {
			return "", err
		}

		attachments = append(attachments, *attachment)
		text.WriteString(`<attachment id="` + *attachment.ID + `"></attachment>`)
	}

	if len(attachments) == 0 {
		return "", errNoFileAttached
	}

	return b.postFiles(msg, teamID, text.String(), attachments)
}

// attachFile uploads fi to drive and returns the attachment referencing it.
func (b *Bmsteams) attachFile(drive *msgraph.DriveItemRequestBuilder, fi config.FileInfo) (*msgraph.ChatMessageAttachment, error) {
	item := drive.ItemWithPath(fi.Name)

	err := b.uploadItem(item, *fi.Data)
	if err != nil {
		return nil, fmt.Errorf("upload %s: %w", fi.Name, err)
	}

	req := item.Request()
	req.Select("id,name,eTag,webDavUrl")

	uploaded, err := req.Get(b.ctx)
	if err != nil {
		return nil, fmt.Errorf("read uploaded %s: %w", fi.Name, err)
	}

	if uploaded.WebDavURL == nil || uploaded.ETag == nil {
		return nil, fmt.Errorf("%w: %s", errNoUploadMetadata, fi.Name)
	}

	// The eTag is "{GUID},<version>": the GUID identifies the attachment.
	attachmentID := strings.Trim(strings.Split(*uploaded.ETag, ",")[0], `"{}`)

	return &msgraph.ChatMessageAttachment{
		ID:          &attachmentID,
		ContentType: new("reference"),
		ContentURL:  uploaded.WebDavURL,
		Name:        uploaded.Name,
	}, nil
}

// postFiles posts one message with text and attachments to the channel, as a
// reply when msg has a parent. It returns the created message ID.
func (b *Bmsteams) postFiles(msg config.Message, teamID, text string, attachments []msgraph.ChatMessageAttachment) (string, error) {
	rmsg := &msgraph.ChatMessage{
		Body:        &msgraph.ItemBody{Content: &text},
		Attachments: attachments,
	}

	messages := b.gc.Teams().ID(teamID).Channels().ID(msg.Channel).Messages()

	var (
		res *msgraph.ChatMessage
		err error
	)

	if msg.ParentValid() {
		res, err = messages.ID(msg.ParentID).Replies().Request().Add(b.ctx, rmsg)
	} else {
		res, err = messages.Request().Add(b.ctx, rmsg)
	}

	if err != nil {
		return "", err
	}

	if res.ID == nil {
		return "", errNoMessageID
	}

	return *res.ID, nil
}

// uploadItem PUTs data as the content of item.
func (b *Bmsteams) uploadItem(item *msgraph.DriveItemRequestBuilder, data []byte) error {
	req, err := http.NewRequestWithContext(b.ctx, http.MethodPut, item.URL()+"/content", bytes.NewReader(data))
	if err != nil {
		return err
	}

	resp, err := item.Request().Client().Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("%w: %s", errUploadStatus, resp.Status)
	}

	return nil
}

func (b *Bmsteams) findFile(weburl string) (string, error) {
	itemRB, err := b.gc.GetDriveItemByURL(b.ctx, weburl)
	if err != nil {
		return "", err
	}
	itemRB.Workbook().Worksheets()
	b.gc.Workbooks()
	item, err := itemRB.Request().Get(b.ctx)
	if err != nil {
		return "", err
	}
	if url, ok := item.GetAdditionalData("@microsoft.graph.downloadUrl"); ok {
		return url.(string), nil
	}
	return "", nil
}

// handleDownloadFile handles file download
func (b *Bmsteams) handleDownloadFile(rmsg *config.Message, filename, weburl string) error {
	realURL, err := b.findFile(weburl)
	if err != nil {
		return err
	}
	// Actually download the file.
	data, err := helper.DownloadFile(realURL)
	if err != nil {
		return fmt.Errorf("download %s failed %#v", weburl, err)
	}

	// If a comment is attached to the file(s) it is in the 'Text' field of the teams messge event
	// and should be added as comment to only one of the files. We reset the 'Text' field to ensure
	// that the comment is not duplicated.
	comment := rmsg.Text
	rmsg.Text = ""
	helper.HandleDownloadData(b.Log, rmsg, filename, comment, weburl, data, b.General)
	return nil
}

func (b *Bmsteams) handleAttachments(rmsg *config.Message, msg msgraph.ChatMessage) {
	for _, a := range msg.Attachments {
		//remove the attachment tags from the text
		rmsg.Text = attachRE.ReplaceAllString(rmsg.Text, "")

		//handle a code snippet (code block)
		if *a.ContentType == "application/vnd.microsoft.card.codesnippet" {
			b.handleCodeSnippet(rmsg, a)
			continue
		}

		//handle the download
		err := b.handleDownloadFile(rmsg, *a.Name, *a.ContentURL)
		if err != nil {
			b.Log.Errorf("download of %s failed: %s", *a.Name, err)
		}
	}
}

type AttachContent struct {
	Language       string `json:"language"`
	CodeSnippetURL string `json:"codeSnippetUrl"`
}

func (b *Bmsteams) handleCodeSnippet(rmsg *config.Message, attach msgraph.ChatMessageAttachment) {
	var content AttachContent
	err := json.Unmarshal([]byte(*attach.Content), &content)
	if err != nil {
		b.Log.Errorf("unmarshal codesnippet failed: %s", err)
		return
	}
	s := strings.Split(content.CodeSnippetURL, "/")
	if len(s) != 13 {
		b.Log.Errorf("codesnippetUrl has unexpected size: %s", content.CodeSnippetURL)
		return
	}
	resp, err := b.gc.Teams().Request().Client().Get(content.CodeSnippetURL)
	if err != nil {
		b.Log.Errorf("retrieving snippet content failed:%s", err)
		return
	}
	defer resp.Body.Close()

	res, err := io.ReadAll(resp.Body)
	if err != nil {
		b.Log.Errorf("reading snippet data failed: %s", err)
		return
	}
	rmsg.Text = rmsg.Text + "\n```" + content.Language + "\n" + string(res) + "\n```\n"
}
