package gmail

import (
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"

	gmailapi "google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
)

func (c *client) SendEmail(rawBytes []byte) error {
	return sendGmailEmailREST(c.rep, c.config, rawBytes)
}

func sendGmailEmailREST(rep report.Reporter, config *Config, rawBytes []byte) error {
	srv, err := GetGmailService(rep, config)
	if err != nil {
		return err
	}

	rawStr := base64.URLEncoding.EncodeToString(rawBytes)
	gMsg := &gmailapi.Message{
		Raw: rawStr,
	}

	_, err = srv.Users.Messages.Send("me", gMsg).Do()
	var gErr *googleapi.Error
	if errors.As(err, &gErr) && mailclient.ServerMayHaveActed(gErr.Code) {
		return fmt.Errorf("failed to send raw email via Gmail REST API: %w: %w", mailclient.ErrSendOutcomeUnknown, err)
	}
	if err != nil {
		return fmt.Errorf("failed to send raw email via Gmail REST API: %w", err)
	}
	return nil
}
