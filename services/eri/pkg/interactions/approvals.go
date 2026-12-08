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

	chooser := r.getApprovalChooser()
	if chooser == nil {
		respondEphemeral(ctx, s, i, "⚠️ Approval service is currently unavailable.")
		return
	}

	decidedBy := strutil.FirstNonEmpty(strings.TrimSpace(user.Username), strings.TrimSpace(user.ID))
	idempotencyKey := "approval:" + approvalID + ":choose:" + i.ID

	chosen, err := chooser.ChooseApproval(ctx, approvalID, approvals.ChooseRequest{
		ApprovalID: approvalID,
		OptionID:   optionID,
		DecidedBy:  decidedBy,
	}, idempotencyKey)
	if err != nil {
		if isPreconditionConflict(err) {
			respondEphemeral(ctx, s, i, "ℹ️ This approval can no longer be updated: "+err.Error())
			return
		}
		log.Printf("[Interactions] ChooseApproval failed for %s (%s): %v", approvalID, optionID, err)
		respondEphemeral(ctx, s, i, "⚠️ Failed to process approval choice: "+err.Error())
		return
	}

	if err := s.InteractionRespond(i.Interaction, approvals.RenderCardInteractionUpdate(chosen), discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to update approval card for interaction %s: %v", i.ID, err)
	}
}

func respondEphemeral(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, content string) {
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: content,
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to send ephemeral response for interaction %s: %v", i.ID, err)
	}
}
