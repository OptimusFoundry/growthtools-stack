package processor

// mocks_test.go is hand-rolled (function-field style) — do not `go generate`
// against this file, it would overwrite the mocks the tests rely on.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	aiblog "meerkat/services/core/internal/ai/blog"
	"meerkat/services/core/internal/ai/mediadescriber"
	"meerkat/services/core/internal/infra/observability"
	"meerkat/services/core/internal/infra/store"

	"github.com/google/uuid"
)

// URLSigner turns an s3 object key into a time-limited HTTPS URL. Same shape
// as media/processor.URLSigner — declared locally to avoid an import cycle.
type URLSigner interface {
	PresignGetURL(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// SitePublisher pushes a published blog post to an external static site repo
// as a branch + commit + PR. Declared locally (same "avoid import cycle"
// rationale as URLSigner) — GitHubProcessor satisfies this structurally.
type SitePublisher interface {
	PublishBlogToSite(ctx context.Context, accountID uuid.UUID, post store.BlogPost) (prURL string, err error)
	DeleteBlogFromSite(ctx context.Context, accountID uuid.UUID, post store.BlogPost) error
}

// BlogGenerator is the interface for the AI blog generator.
type BlogGenerator interface {
	Generate(ctx context.Context, req aiblog.Request) (aiblog.Result, error)
	GenerateStream(ctx context.Context, req aiblog.Request) (<-chan aiblog.BlogEvent, error)
}

// blogMediaPresignTTL is intentionally long because the URL gets baked into
// the stored markdown. One hour (the media-processor default) would make
// images 404 almost immediately. Until we switch to a stable public-media
// route, a 7-day window at least survives the authoring session and the
// first day of the post being live.
const blogMediaPresignTTL = 7 * 24 * time.Hour

// BlogStore defines the database operations required by BlogProcessor
type BlogStore interface {
	CreateBlogPost(ctx context.Context, params store.CreateBlogPostParams) (store.BlogPost, error)
	GetBlogPostByID(ctx context.Context, accountID, postID uuid.UUID) (store.BlogPost, error)
	GetBlogPostBySlug(ctx context.Context, accountID uuid.UUID, slug string) (store.BlogPost, error)
	ListBlogPosts(ctx context.Context, accountID uuid.UUID, status *string, limit, offset int) ([]store.BlogPostListItem, error)
	UpdateBlogPost(ctx context.Context, accountID, id uuid.UUID, params store.UpdateBlogPostParams) (store.BlogPost, error)
	DeleteBlogPost(ctx context.Context, accountID, postID uuid.UUID) error
	PublishBlogPost(ctx context.Context, accountID, id uuid.UUID) (store.BlogPost, error)
	SetBlogPostSitePR(ctx context.Context, accountID, postID uuid.UUID, prURL string) (store.BlogPost, error)
	GetMediaByIDs(ctx context.Context, ids []uuid.UUID) ([]store.Media, error)
	GetVoiceProfileByAccount(ctx context.Context, accountID uuid.UUID) (store.VoiceProfile, error)
}

var (
	ErrBlogPostNotFound     = errors.New("blog post not found")
	ErrSlugAlreadyExists    = errors.New("slug already exists")
	ErrBlogGenerationFailed = errors.New("blog generation failed")
	ErrBlogPostNotPublished = errors.New("blog post is not published")
)

// BlogStreamCallbacks holds callbacks for streaming blog generation.
type BlogStreamCallbacks struct {
	OnPhase func(phase string)        // phases: "generating", "done"
	OnChunk func(chunk string)        // raw markdown delta from AI
	OnDone  func(post store.BlogPost) // final persisted post (media_ids only — frontend already has media metadata locally)
	OnError func(err error)           // terminal error — no further callbacks fire
}

// BlogPostWithMedia bundles a blog post with its attached media, hydrated
// (and presigned) on the server so the editor doesn't need a second roundtrip
// to render thumbnails. Mirrors PostWithPlatformPosts in posts/processor.
type BlogPostWithMedia struct {
	Post  store.BlogPost `json:"post"`
	Media []store.Media  `json:"media"`
}

// BlogPublishResult is the response envelope for both publish and
// retry-publish. SitePublishError is a transient report of the last
// site-publish attempt only — never persisted.
type BlogPublishResult struct {
	Post             store.BlogPost `json:"post"`
	SitePublishError string         `json:"site_publish_error,omitempty"`
}

// DeleteBlogPostResult is the response envelope for delete. SiteDeleteError
// is a transient report of the last site-delete attempt only — never
// persisted, and never blocks the internal delete succeeding.
type DeleteBlogPostResult struct {
	Message         string `json:"message"`
	SiteDeleteError string `json:"site_delete_error,omitempty"`
}

// blogSlugPattern strips everything that is not a-z0-9.
var blogSlugPattern = regexp.MustCompile(`[^a-z0-9]+`)

// blogSlugify lowercases, replaces runs of non-alphanumerics with hyphens, and
// trims leading / trailing hyphens. Empty result defaults to "post".
func blogSlugify(title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	s = blogSlugPattern.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "post"
	}
	return s
}

// blogResolveUniqueSlug looks up the natural slug once. If it is free, return
// it. If a row already owns it for this account, append an 8-character UUID
// suffix and return that. No retry loop — the suffix is effectively
// collision-free.
func (p *BlogProcessor) blogResolveUniqueSlug(ctx context.Context, accountID uuid.UUID, base string) (string, error) {
	_, err := p.store.GetBlogPostBySlug(ctx, accountID, base)
	if errors.Is(err, store.ErrNotFound) {
		return base, nil
	}
	if err != nil {
		return "", err
	}
	suffix := strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
	return fmt.Sprintf("%s-%s", base, suffix), nil
}

type BlogProcessor struct {
	store         BlogStore
	blogGen       BlogGenerator
	urlSigner     URLSigner
	sitePublisher SitePublisher
	logger        *observability.Logger
}

func New(store BlogStore, blogGen BlogGenerator, logger *observability.Logger) BlogProcessor {
	return BlogProcessor{
		store:   store,
		blogGen: blogGen,
		logger:  logger,
	}
}

// SetURLSigner wires the presigner used to turn `s3://` media URLs into
// browser-resolvable HTTPS URLs before they're baked into generated markdown.
// Matches the setter pattern used by media/workers processors. Optional — if
// nil, `s3://` URLs are skipped.
func (p *BlogProcessor) SetURLSigner(signer URLSigner) {
	p.urlSigner = signer
}

// SetSitePublisher wires the dependency that pushes a published blog post to
// an external site repo. Nil (the default) means site-publish is a no-op —
// matches SetURLSigner's optional-dependency pattern.
func (p *BlogProcessor) SetSitePublisher(sp SitePublisher) {
	p.sitePublisher = sp
}

func (p *BlogProcessor) CreateBlogPost(ctx context.Context, params store.CreateBlogPostParams) (store.BlogPost, error) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: params.AccountID.String()},
		observability.Field{Key: "slug", Value: params.Slug},
		observability.Field{Key: "operation", Value: "create_blog_post"},
	)

	existing, err := p.store.GetBlogPostBySlug(ctx, params.AccountID, params.Slug)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		p.logger.Error(ctx, "failed to check for slug uniqueness", err)
		return store.BlogPost{}, ErrBlogPostNotFound
	}
	if existing.ID != uuid.Nil {
		return store.BlogPost{}, ErrSlugAlreadyExists
	}

	created, err := p.store.CreateBlogPost(ctx, params)
	if err != nil {
		p.logger.Error(ctx, "failed to create blog post", err)
		return store.BlogPost{}, ErrBlogPostNotFound
	}
	return created, nil
}

func (p *BlogProcessor) GetBlogPost(ctx context.Context, accountID, postID uuid.UUID) (BlogPostWithMedia, error) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: accountID.String()},
		observability.Field{Key: "post_id", Value: postID.String()},
		observability.Field{Key: "operation", Value: "get_blog_post"},
	)

	post, err := p.store.GetBlogPostByID(ctx, accountID, postID)
	if err != nil {
		p.logger.Error(ctx, "failed to get blog post", err)
		if errors.Is(err, store.ErrNotFound) {
			return BlogPostWithMedia{}, ErrBlogPostNotFound
		}
		return BlogPostWithMedia{}, err
	}

	media := p.hydrateBlogMedia(ctx, post.MediaIDs)
	return BlogPostWithMedia{Post: post, Media: media}, nil
}

// hydrateBlogMedia loads media rows for the given IDs and presigns any `s3://`
// URLs so the editor can render thumbnails directly. Errors are logged and the
// media slice is returned empty rather than failing the request — missing
// thumbnails are a degraded UX, not a fatal one.
func (p *BlogProcessor) hydrateBlogMedia(ctx context.Context, ids store.UUIDArray) []store.Media {
	out := make([]store.Media, 0)
	if len(ids) == 0 {
		return out
	}
	fetched, err := p.store.GetMediaByIDs(ctx, []uuid.UUID(ids))
	if err != nil {
		p.logger.Error(ctx, "failed to load media for blog post", err)
		return out
	}
	for i := range fetched {
		p.presignBlogMedia(ctx, &fetched[i])
	}
	return fetched
}

// presignBlogMedia rewrites an `s3://` media URL to a presigned HTTPS URL in
// place. Non-`s3://` URLs are left alone. Errors are logged and the URL is
// left unchanged — same policy as posts/processor.presignMediaURL.
func (p *BlogProcessor) presignBlogMedia(ctx context.Context, m *store.Media) {
	if p.urlSigner == nil || m == nil || !strings.HasPrefix(m.S3URL, "s3://") {
		return
	}
	signed, err := p.urlSigner.PresignGetURL(ctx, m.S3Key, blogMediaPresignTTL)
	if err != nil {
		p.logger.Error(ctx, "failed to presign media url for blog response", err)
		return
	}
	m.S3URL = signed
}

func (p *BlogProcessor) ListBlogPosts(ctx context.Context, accountID uuid.UUID, status *string, limit, offset int) ([]store.BlogPostListItem, error) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: accountID.String()},
		observability.Field{Key: "operation", Value: "list_blog_posts"},
	)

	posts, err := p.store.ListBlogPosts(ctx, accountID, status, limit, offset)
	if err != nil {
		p.logger.Error(ctx, "failed to list blog posts", err)
		return nil, err
	}
	return posts, nil
}

func (p *BlogProcessor) UpdateBlogPost(ctx context.Context, accountID, postID uuid.UUID, params store.UpdateBlogPostParams) (store.BlogPost, error) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: accountID.String()},
		observability.Field{Key: "post_id", Value: postID.String()},
		observability.Field{Key: "operation", Value: "update_blog_post"},
	)

	updated, err := p.store.UpdateBlogPost(ctx, accountID, postID, params)
	if err != nil {
		p.logger.Error(ctx, "failed to update blog post", err)
		if errors.Is(err, store.ErrNotFound) {
			return store.BlogPost{}, ErrBlogPostNotFound
		}
		return store.BlogPost{}, err
	}
	return updated, nil
}

func (p *BlogProcessor) DeleteBlogPost(ctx context.Context, accountID, postID uuid.UUID) (DeleteBlogPostResult, error) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: accountID.String()},
		observability.Field{Key: "post_id", Value: postID.String()},
		observability.Field{Key: "operation", Value: "delete_blog_post"},
	)

	post, err := p.store.GetBlogPostByID(ctx, accountID, postID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return DeleteBlogPostResult{}, ErrBlogPostNotFound
		}
		p.logger.Error(ctx, "failed to get blog post for deletion", err)
		return DeleteBlogPostResult{}, err
	}

	var siteDeleteError string
	if p.sitePublisher != nil {
		if err := p.sitePublisher.DeleteBlogFromSite(ctx, accountID, post); err != nil {
			p.logger.Error(ctx, "failed to delete blog post from site", err)
			siteDeleteError = err.Error()
		}
	}

	if err := p.store.DeleteBlogPost(ctx, accountID, postID); err != nil {
		p.logger.Error(ctx, "failed to delete blog post", err)
		if errors.Is(err, store.ErrNotFound) {
			return DeleteBlogPostResult{}, ErrBlogPostNotFound
		}
		return DeleteBlogPostResult{}, err
	}

	return DeleteBlogPostResult{Message: "Blog post deleted successfully", SiteDeleteError: siteDeleteError}, nil
}

func (p *BlogProcessor) PublishBlogPost(ctx context.Context, accountID, postID uuid.UUID) (BlogPublishResult, error) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: accountID.String()},
		observability.Field{Key: "post_id", Value: postID.String()},
		observability.Field{Key: "operation", Value: "publish_blog_post"},
	)

	_, err := p.store.GetBlogPostByID(ctx, accountID, postID)
	if err != nil {
		p.logger.Error(ctx, "failed to get blog post for publishing", err)
		if errors.Is(err, store.ErrNotFound) {
			return BlogPublishResult{}, ErrBlogPostNotFound
		}
		return BlogPublishResult{}, err
	}

	published, err := p.store.PublishBlogPost(ctx, accountID, postID)
	if err != nil {
		p.logger.Error(ctx, "failed to publish blog post", err)
		if errors.Is(err, store.ErrNotFound) {
			return BlogPublishResult{}, ErrBlogPostNotFound
		}
		return BlogPublishResult{}, err
	}

	return p.attemptSitePublish(ctx, accountID, postID, published), nil
}

// attemptSitePublish runs the site-publish attempt for an already-published
// post and folds the outcome into a BlogPublishResult. Internal publish state
// (published) is never rolled back regardless of outcome (AC6).
func (p *BlogProcessor) attemptSitePublish(ctx context.Context, accountID, postID uuid.UUID, published store.BlogPost) BlogPublishResult {
	if p.sitePublisher == nil {
		return BlogPublishResult{Post: published}
	}

	prURL, err := p.sitePublisher.PublishBlogToSite(ctx, accountID, published)
	if err != nil {
		p.logger.Error(ctx, "failed to publish blog post to site", err)
		return BlogPublishResult{Post: published, SitePublishError: err.Error()}
	}
	if prURL == "" {
		return BlogPublishResult{Post: published}
	}

	updated, err := p.store.SetBlogPostSitePR(ctx, accountID, postID, prURL)
	if err != nil {
		p.logger.Error(ctx, "failed to persist site PR url", err)
		return BlogPublishResult{Post: published, SitePublishError: err.Error()}
	}
	return BlogPublishResult{Post: updated}
}

// RetrySitePublish re-runs the site-publish attempt for an already-published
// post without re-flipping internal status — a fresh branch/commit/PR every
// time, no resume of a prior attempt.
func (p *BlogProcessor) RetrySitePublish(ctx context.Context, accountID, postID uuid.UUID) (BlogPublishResult, error) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: accountID.String()},
		observability.Field{Key: "post_id", Value: postID.String()},
		observability.Field{Key: "operation", Value: "retry_site_publish"},
	)

	post, err := p.store.GetBlogPostByID(ctx, accountID, postID)
	if err != nil {
		p.logger.Error(ctx, "failed to get blog post for retry", err)
		if errors.Is(err, store.ErrNotFound) {
			return BlogPublishResult{}, ErrBlogPostNotFound
		}
		return BlogPublishResult{}, err
	}
	if post.Status != store.BlogStatusPublished {
		return BlogPublishResult{}, ErrBlogPostNotPublished
	}

	return p.attemptSitePublish(ctx, accountID, postID, post), nil
}

// GenerateBlogPost uses the AI to generate a blog post from the given
// instruction and keywords, then persists it as a draft. mediaIDs are stored
// with the post so the frontend can reconstruct thumbnails.
func (p *BlogProcessor) GenerateBlogPost(ctx context.Context, accountID uuid.UUID, instruction string, keywords []string, mediaIDs []uuid.UUID) (store.BlogPost, error) {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: accountID.String()},
		observability.Field{Key: "operation", Value: "generate_blog_post"},
	)

	mediaItems := p.buildMediaItems(ctx, mediaIDs)
	voice := p.getVoiceContext(ctx, accountID)
	req := aiblog.Request{Prompt: instruction, Keywords: keywords, Media: mediaItems, Voice: voice}

	result, err := p.blogGen.Generate(ctx, req)
	if err != nil {
		p.logger.Error(ctx, "blog AI generation failed", err)
		return store.BlogPost{}, ErrBlogGenerationFailed
	}

	slug, err := p.blogResolveUniqueSlug(ctx, accountID, blogSlugify(result.Title))
	if err != nil {
		p.logger.Error(ctx, "failed to resolve unique slug", err)
		return store.BlogPost{}, ErrBlogGenerationFailed
	}

	kws := store.StringArray(result.Keywords)
	if kws == nil {
		kws = store.StringArray{}
	}
	mids := store.UUIDArray(mediaIDs)
	if mids == nil {
		mids = store.UUIDArray{}
	}

	params := store.CreateBlogPostParams{
		AccountID:         accountID,
		Title:             result.Title,
		Slug:              slug,
		Content:           result.Content,
		Status:            store.BlogStatusDraft,
		Keywords:          kws,
		MediaIDs:          mids,
		SourceInstruction: &instruction,
	}
	if result.Excerpt != "" {
		params.Excerpt = &result.Excerpt
	}
	if result.SEOTitle != "" {
		params.SEOTitle = &result.SEOTitle
	}
	if result.MetaDescription != "" {
		params.MetaDescription = &result.MetaDescription
	}
	if result.OGTitle != "" {
		params.OGTitle = &result.OGTitle
	}
	if result.OGDescription != "" {
		params.OGDescription = &result.OGDescription
	}

	post, err := p.store.CreateBlogPost(ctx, params)
	if err != nil {
		p.logger.Error(ctx, "failed to persist generated blog post", err)
		return store.BlogPost{}, ErrBlogGenerationFailed
	}
	return post, nil
}

// StreamGenerateBlogPost streams blog post generation via AI and persists the
// result atomically once the full response is validated. Callbacks are invoked
// as generation progresses: OnPhase("generating") before streaming starts,
// OnChunk for each AI token, OnPhase("done") and OnDone after DB persist.
// OnError is called on any terminal error; no further callbacks fire after it.
func (p *BlogProcessor) StreamGenerateBlogPost(
	ctx context.Context,
	accountID uuid.UUID,
	instruction string,
	keywords []string,
	mediaIDs []uuid.UUID,
	cb BlogStreamCallbacks,
) error {
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "account_id", Value: accountID.String()},
		observability.Field{Key: "operation", Value: "stream_generate_blog_post"},
	)

	mediaItems := p.buildMediaItems(ctx, mediaIDs)
	voice := p.getVoiceContext(ctx, accountID)
	cb.OnPhase("generating")

	ch, _ := p.blogGen.GenerateStream(ctx, aiblog.Request{Prompt: instruction, Keywords: keywords, Media: mediaItems, Voice: voice})
	for evt := range ch {
		switch e := evt.(type) {
		case aiblog.BlogChunkEvent:
			cb.OnChunk(e.Chunk)
		case aiblog.BlogDoneEvent:
			slug, err := p.blogResolveUniqueSlug(ctx, accountID, blogSlugify(e.Result.Title))
			if err != nil {
				p.logger.Error(ctx, "failed to resolve unique slug", err)
				cb.OnError(ErrBlogGenerationFailed)
				return ErrBlogGenerationFailed
			}

			kws := store.StringArray(e.Result.Keywords)
			if kws == nil {
				kws = store.StringArray{}
			}
			mids := store.UUIDArray(mediaIDs)
			if mids == nil {
				mids = store.UUIDArray{}
			}

			params := store.CreateBlogPostParams{
				AccountID:         accountID,
				Title:             e.Result.Title,
				Slug:              slug,
				Content:           e.Result.Content,
				Status:            store.BlogStatusDraft,
				Keywords:          kws,
				MediaIDs:          mids,
				SourceInstruction: &instruction,
			}
			if e.Result.Excerpt != "" {
				params.Excerpt = &e.Result.Excerpt
			}
			if e.Result.SEOTitle != "" {
				params.SEOTitle = &e.Result.SEOTitle
			}
			if e.Result.MetaDescription != "" {
				params.MetaDescription = &e.Result.MetaDescription
			}
			if e.Result.OGTitle != "" {
				params.OGTitle = &e.Result.OGTitle
			}
			if e.Result.OGDescription != "" {
				params.OGDescription = &e.Result.OGDescription
			}

			post, err := p.store.CreateBlogPost(ctx, params)
			if err != nil {
				p.logger.Error(ctx, "failed to persist generated blog post", err)
				cb.OnError(ErrBlogGenerationFailed)
				return ErrBlogGenerationFailed
			}

			cb.OnPhase("done")
			cb.OnDone(post)
		case aiblog.BlogErrorEvent:
			cb.OnError(e.Err)
			return e.Err
		}
	}
	return nil
}

// getVoiceContext fetches the account's voice profile and converts it to
// aiblog.VoiceContext. Mirrors content/processor.getVoiceContext — voice is
// optional, so any error (including "not configured") just means the post
// generates without one rather than failing the request.
func (p *BlogProcessor) getVoiceContext(ctx context.Context, accountID uuid.UUID) *aiblog.VoiceContext {
	vp, err := p.store.GetVoiceProfileByAccount(ctx, accountID)
	if err != nil {
		return nil
	}

	vc := &aiblog.VoiceContext{
		Tone:         vp.Tone,
		Style:        vp.Style,
		ExamplePosts: vp.ExamplePosts,
	}
	if vp.Industry != nil {
		vc.Industry = *vp.Industry
	}
	if vp.TargetAudience != nil {
		vc.TargetAudience = *vp.TargetAudience
	}
	if vp.CustomInstructions != nil {
		vc.CustomInstructions = *vp.CustomInstructions
	}
	return vc
}

// buildMediaItems converts store media rows into aiblog.MediaItem, presigning
// URLs and populating descriptions from alt text. Images and videos that can't
// be presigned are skipped.
func (p *BlogProcessor) buildMediaItems(ctx context.Context, mediaIDs []uuid.UUID) []aiblog.MediaItem {
	if len(mediaIDs) == 0 {
		return nil
	}
	media, err := p.store.GetMediaByIDs(ctx, mediaIDs)
	if err != nil {
		p.logger.Error(ctx, "failed to load media for blog generation", err)
		return nil
	}
	out := make([]aiblog.MediaItem, 0, len(media))
	for _, m := range media {
		url := m.S3URL
		if strings.HasPrefix(url, "s3://") {
			if p.urlSigner == nil {
				continue
			}
			signed, err := p.urlSigner.PresignGetURL(ctx, m.S3Key, blogMediaPresignTTL)
			if err != nil {
				p.logger.Error(ctx, "failed to presign media url for blog generation", err)
				continue
			}
			url = signed
		}

		// Build description from alt text if available.
		desc := mediadescriber.Description{Usable: false}
		if m.AltText != nil && *m.AltText != "" {
			desc = mediadescriber.Description{
				Description: *m.AltText,
				Usable:      true,
			}
		}

		out = append(out, aiblog.MediaItem{
			Description: desc,
			URL:         url,
		})
	}
	return out
}
