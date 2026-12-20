package interactions

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/restatedev/sdk-go/ingress"

	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/eri/pkg/approvals"
)

const defaultApprovalSyncWait = 1500 * time.Millisecond

type approvalCardRefresher interface {
	RefreshApprovalCard(ctx context.Context, approvalID string) error
}

type chooseApprovalResult struct {
	chosen approvals.Approval
	err    error
}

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

func (r *Router) getApprovalSyncWait() time.Duration {
	if r.approvalSyncWait > 0 {
		return r.approvalSyncWait
	}
	return defaultApprovalSyncWait
}

func (r *Router) handleComponent(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, user *discordgo.User) {
	data := i.MessageComponentData()
	if rawID, ok := strings.CutPrefix(data.CustomID, ideaDismissPrefix); ok {
		r.handleIdeaDismiss(ctx, s, i, rawID)
		return
	}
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

	done := make(chan chooseApprovalResult, 1)
	r.bgWg.Go(func() {
		chosen, err := chooser.ChooseApproval(ctx, approvalID, approvals.ChooseRequest{
			ApprovalID:          approvalID,
			OptionID:            optionID,
			DecidedBy:           decidedBy,
			SkipInitialCardSync: true,
		}, idempotencyKey)
		done <- chooseApprovalResult{chosen: chosen, err: err}
	})

	refreshCard := func() {
		if refresher, ok := chooser.(approvalCardRefresher); ok {
			r.bgWg.Go(func() {
				if err := refresher.RefreshApprovalCard(ctx, approvalID); err != nil {
					log.Printf("[Interactions] RefreshApprovalCard failed for %s: %v", approvalID, err)
				}
			})
		}
	}

	timer := time.NewTimer(r.getApprovalSyncWait())
	defer timer.Stop()

	select {
	case res := <-done:
		if res.err != nil {
			if isPreconditionConflict(res.err) {
				respondEphemeral(ctx, s, i, "ℹ️ This approval can no longer be updated: "+res.err.Error())
				return
			}
			log.Printf("[Interactions] ChooseApproval failed for %s (%s): %v", approvalID, optionID, res.err)
			respondEphemeral(ctx, s, i, "⚠️ Failed to process approval choice: "+res.err.Error())
			return
		}
		if err := s.InteractionRespond(i.Interaction, approvals.RenderCardInteractionUpdate(res.chosen), discordgo.WithContext(ctx)); err != nil {
			log.Printf("[Interactions] Failed to update approval card for interaction %s: %v", i.ID, err)
		}
		refreshCard()
	case <-timer.C:
		if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseDeferredMessageUpdate,
		}, discordgo.WithContext(ctx)); err != nil {
			log.Printf("[Interactions] Failed to defer slow approval component interaction %s: %v", i.ID, err)
			return
		}
		r.bgWg.Go(func() {
			res := <-done
			if res.err != nil {
				if isPreconditionConflict(res.err) {
					sendEphemeralFollowup(ctx, s, i, "ℹ️ This approval can no longer be updated: "+res.err.Error())
					return
				}
				log.Printf("[Interactions] ChooseApproval failed for %s (%s): %v", approvalID, optionID, res.err)
				sendEphemeralFollowup(ctx, s, i, "⚠️ Failed to process approval choice: "+res.err.Error())
				return
			}
			refreshCard()
		})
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

func sendEphemeralFollowup(ctx context.Context, s *discordgo.Session, i *discordgo.InteractionCreate, content string) {
	if _, err := s.FollowupMessageCreate(i.Interaction, true, &discordgo.WebhookParams{
		Content: content,
		Flags:   discordgo.MessageFlagsEphemeral,
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("[Interactions] Failed to send ephemeral followup for interaction %s: %v", i.ID, err)
	}
}
