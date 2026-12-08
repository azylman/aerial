package interactions

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/restatedev/sdk-go/ingress"

	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/eri/pkg/approvals"
)

type httpStatusCoder interface {
	error
	HTTPStatusCode() int
}

func isPreconditionConflict(err error) bool {
	if sc, ok := errors.AsType[httpStatusCoder](err); ok && sc.HTTPStatusCode() == http.StatusPreconditionFailed {
		return true
	}
	if ie, ok := errors.AsType[ingress.Error](err); ok && int(ie.Code()) == http.StatusPreconditionFailed {
		return true
	}
	return false
}

func (r *Router) getApprovalChooser() ApprovalChooser {
	if r.deps.ApprovalChooserProvider != nil {
		return r.deps.ApprovalChooserProvider()
	}
	return nil
}

func (r *Router) handleComponent(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, user *discordgo.User) {
	data := i.MessageComponentData()
	approvalID, optionID, ok := approvals.ParseCustomID(data.CustomID)
	if !ok {
		return
	}

	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredMessageUpdate,
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to defer approval component interaction %s: %v", i.ID, err)
		return
	}

	decidedBy := strutil.FirstNonEmpty(strings.TrimSpace(user.Username), strings.TrimSpace(user.ID))
	idempotencyKey := "approval:" + approvalID + ":choose:" + i.ID
	bgCtx := context.WithoutCancel(ctx)

	r.bgWg.Go(func() {
		chooser := r.getApprovalChooser()
		if chooser == nil {
			sendEphemeralFollowup(bgCtx, s, i, "⚠️ Approval service is currently unavailable.")
			return
		}
		_, err := chooser.ChooseApproval(bgCtx, approvalID, approvals.ChooseRequest{
			ApprovalID: approvalID,
			OptionID:   optionID,
			DecidedBy:  decidedBy,
		}, idempotencyKey)
		if err != nil {
			if isPreconditionConflict(err) {
				sendEphemeralFollowup(bgCtx, s, i, "ℹ️ This approval can no longer be updated: "+err.Error())
				return
			}
			log.Printf("[Interactions] ChooseApproval failed for %s (%s): %v", approvalID, optionID, err)
			sendEphemeralFollowup(bgCtx, s, i, "⚠️ Failed to process approval choice: "+err.Error())
		}
	})
}

func sendEphemeralFollowup(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, content string) {
	if _, err := s.FollowupMessageCreate(i.Interaction, true, &discordgo.WebhookParams{
		Content: content,
		Flags:   discordgo.MessageFlagsEphemeral,
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to send ephemeral followup for interaction %s: %v", i.ID, err)
	}
}
