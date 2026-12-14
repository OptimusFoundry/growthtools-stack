package processor

//go:generate go run go.uber.org/mock/mockgen@latest -source=processor.go -destination=mocks_test.go -package=processor

import (
	"context"
	"errors"
	"fmt"

	platformdb "meerkat/platform/db"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/ai/componentmatcher"
	githubProcessor "meerkat/services/core/internal/github/processor"
	storybookclient "meerkat/services/core/internal/infra/clients/storybook"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"

	"github.com/google/uuid"
)

// ShowcaseStore defines the database operations required by ShowcaseProcessor.
type ShowcaseStore interface {
	GetAccountByID(ctx context.Context, accountID uuid.UUID) (store.Account, error)
	GetGitHubConnectionByUserID(ctx context.Context, userID uuid.UUID) (store.GitHubConnection, error)
	ListGitHubReposByConnection(ctx context.Context, connectionID uuid.UUID) ([]store.GitHubRepo, error)
	CreateShowcaseJob(ctx context.Context, params store.CreateShowcaseJobParams) (store.ShowcaseJob, error)
	UpdateShowcaseJobStatus(ctx context.Context, jobID uuid.UUID, status string) error
	BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error)
}

// StorybookClient defines the Storybook index fetch operation required by
// ShowcaseProcessor.
type StorybookClient interface {
	FetchIndex(ctx context.Context, baseURL string) (storybookclient.Index, error)
}

// OutboxWriter defines the outbox write required by ShowcaseProcessor.
type OutboxWriter interface {
	Insert(ctx context.Context, events ...outbox.Event) error
}

var (
	ErrStorybookNotConfigured = errors.New("account has no repo with storybook configured")
	ErrNoComponentMatch       = errors.New("brief did not confidently match a single component")
	ErrPublishFailed          = errors.New("failed to enqueue showcase capture request")
	ErrCaptureRequestTooLarge = errors.New("showcase capture request is too large")
)

// ShowcaseProcessor implements the business logic for turning a natural
// language brief into a queued showcase capture job.
type ShowcaseProcessor struct {
	store           ShowcaseStore
	storybookClient StorybookClient
	matcher         *componentmatcher.Matcher
	outbox          OutboxWriter
	logger          *observability.Logger
}

// New constructs a ShowcaseProcessor.
func New(store ShowcaseStore, storybookClient StorybookClient, matcher *componentmatcher.Matcher, outboxWriter OutboxWriter, logger *observability.Logger) ShowcaseProcessor {
	return ShowcaseProcessor{
		store:           store,
		storybookClient: storybookClient,
		matcher:         matcher,
		outbox:          outboxWriter,
		logger:          logger,
	}
}

// CreateShowcaseJob resolves a natural-language brief to a single Storybook
// component and enqueues a capture request for it.
func (p *ShowcaseProcessor) CreateShowcaseJob(ctx context.Context, accountID uuid.UUID, brief string) (jobID uuid.UUID, err error) {
	account, err := p.store.GetAccountByID(ctx, accountID)
	if err != nil {
		p.logger.Error(ctx, "failed to load account for showcase job", err)
		return uuid.Nil, fmt.Errorf("get account: %w", err)
	}

	connection, err := p.store.GetGitHubConnectionByUserID(ctx, account.OwnerUserID)
	if err != nil {
		return uuid.Nil, ErrStorybookNotConfigured
	}

	repos, err := p.store.ListGitHubReposByConnection(ctx, connection.ID)
	if err != nil {
		p.logger.Error(ctx, "failed to list github repos for showcase job", err)
		return uuid.Nil, fmt.Errorf("list github repos: %w", err)
	}

	var repo *store.GitHubRepo
	for i := range repos {
		if repos[i].StorybookURL != nil {
			repo = &repos[i]
			break
		}
	}
	if repo == nil {
		return uuid.Nil, ErrStorybookNotConfigured
	}

	index, err := p.storybookClient.FetchIndex(ctx, *repo.StorybookURL)
	if err != nil {
		p.logger.Error(ctx, "failed to fetch storybook index for showcase job", err)
		return uuid.Nil, fmt.Errorf("fetch storybook index: %w", err)
	}

	names := distinctComponentNames(index)
	matched, err := p.matcher.Resolve(ctx, brief, names)
	if err != nil {
		return uuid.Nil, err
	}
	if matched == nil {
		return uuid.Nil, ErrNoComponentMatch
	}

	storyIDs, storyComponents := storyIDsForComponent(index, *matched)

	txCtx, tx, err := p.store.BeginTx(ctx)
	if err != nil {
		p.logger.Error(ctx, "failed to begin showcase job transaction", err)
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	job, err := p.store.CreateShowcaseJob(txCtx, store.CreateShowcaseJobParams{
		AccountID:     accountID,
		Brief:         brief,
		ComponentName: *matched,
		StoryIDs:      storyIDs,
	})
	if err != nil {
		p.logger.Error(ctx, "failed to create showcase job", err)
		return uuid.Nil, fmt.Errorf("create showcase job: %w", err)
	}

	if err := p.store.UpdateShowcaseJobStatus(txCtx, job.ID, "capturing"); err != nil {
		p.logger.Error(ctx, "failed to update showcase job status", err)
		return uuid.Nil, fmt.Errorf("update showcase job status: %w", err)
	}

	req := githubProcessor.CaptureRequest{
		CommitID:        job.ID,
		SHA:             job.ID.String(),
		StoryIDs:        storyIDs,
		StorybookURL:    *repo.StorybookURL,
		StoryComponents: storyComponents,
	}
	insertErr := p.outbox.Insert(txCtx, outbox.Event{
		AccountID: accountID,
		Topic:     topics.GitHubCaptureRequests,
		Type:      "showcase.capture.requested",
		Key:       job.ID.String(),
		Payload:   req,
	})
	if insertErr != nil {
		p.logger.Error(ctx, "failed to enqueue showcase capture request", insertErr)
		if errors.Is(insertErr, outbox.ErrEventTooLarge) {
			return uuid.Nil, ErrCaptureRequestTooLarge
		}
		return uuid.Nil, fmt.Errorf("%w: %w", ErrPublishFailed, insertErr)
	}

	if err := tx.Commit(); err != nil {
		p.logger.Error(ctx, "failed to commit showcase job transaction", err)
		return uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}

	return job.ID, nil
}
