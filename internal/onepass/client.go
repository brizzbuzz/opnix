package onepass

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/1password/onepassword-sdk-go"
	"github.com/brizzbuzz/opnix/internal/errors"
)

const (
	defaultInitAttempts    = 3
	defaultResolveAttempts = 3
)

type sdkSecretsAPI interface {
	Resolve(context.Context, string) (string, error)
	ResolveAll(context.Context, []string) (onepassword.ResolveAllResponse, error)
}

type sdkVaultsAPI interface {
	List(context.Context, ...onepassword.VaultListParams) ([]onepassword.VaultOverview, error)
}

type sdkItemsAPI interface {
	Get(context.Context, string, string) (onepassword.Item, error)
	List(context.Context, string, ...onepassword.ItemListFilter) ([]onepassword.ItemOverview, error)
}

type sdkFilesAPI interface {
	Read(context.Context, string, string, onepassword.FileAttributes) ([]byte, error)
}

type sdkAPIs struct {
	secrets sdkSecretsAPI
	vaults  sdkVaultsAPI
	items   sdkItemsAPI
	files   sdkFilesAPI
}

type Client struct {
	secrets sdkSecretsAPI
	vaults  sdkVaultsAPI
	items   sdkItemsAPI
	files   sdkFilesAPI
}

var (
	newSDKClient = func(ctx context.Context, token string) (sdkAPIs, error) {
		client, err := onepassword.NewClient(
			ctx,
			onepassword.WithServiceAccountToken(token),
			onepassword.WithIntegrationInfo("NixOS Secrets Integration", "v1.0.0"),
		)
		if err != nil {
			return sdkAPIs{}, err
		}
		items := client.Items()
		return sdkAPIs{
			secrets: client.Secrets(),
			vaults:  client.Vaults(),
			items:   items,
			files:   items.Files(),
		}, nil
	}
)

// GetToken retrieves token from environment or file
func GetToken(tokenFile string) (string, error) {
	// First try environment variable
	if token := os.Getenv("OP_SERVICE_ACCOUNT_TOKEN"); token != "" {
		return token, nil
	}

	// Then try token file
	if tokenFile != "" {
		data, err := os.ReadFile(tokenFile)
		if err != nil {
			return "", errors.TokenError(
				fmt.Sprintf("Failed to read token file: %s", err.Error()),
				tokenFile,
				err,
			)
		}
		token := strings.TrimSpace(string(data))
		if len(token) == 0 {
			return "", errors.TokenError(
				"Token file is empty",
				tokenFile,
				nil,
			)
		}
		return token, nil
	}

	return "", errors.TokenError(
		"No token provided - neither OP_SERVICE_ACCOUNT_TOKEN environment variable nor token file specified",
		tokenFile,
		nil,
	)
}

func NewClient(tokenFile string) (*Client, error) {
	return NewClientContext(context.Background(), tokenFile)
}

// NewClientContext initializes the SDK within the caller's retrieval budget.
func NewClientContext(ctx context.Context, tokenFile string) (*Client, error) {
	token, err := GetToken(tokenFile)
	if err != nil {
		return nil, err
	}

	apis, err := retryOperation(ctx, defaultInitAttempts, "Initializing 1Password client", func() (sdkAPIs, error) {
		return newSDKClient(ctx, token)
	})
	if err != nil {
		return nil, errors.OnePasswordError(
			"Initializing 1Password client",
			"Failed to create 1Password SDK client - check token validity",
			err,
		)
	}

	return &Client{secrets: apis.secrets, vaults: apis.vaults, items: apis.items, files: apis.files}, nil
}

func (c *Client) ResolveSecret(reference string) (string, error) {
	secrets, err := c.ResolveSecrets(context.Background(), []string{reference})
	if err != nil {
		return "", err
	}
	return secrets[reference], nil
}

// ResolveSecrets resolves a batch of field references within ctx.
func (c *Client) ResolveSecrets(ctx context.Context, references []string) (map[string]string, error) {
	response, err := retryOperation(ctx, defaultResolveAttempts, "Resolving 1Password references", func() (onepassword.ResolveAllResponse, error) {
		return c.secrets.ResolveAll(ctx, references)
	}, shouldRetryProviderError)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.OnePasswordError(
			"Resolving 1Password secrets",
			"Failed to resolve 1Password references",
			classifyTopLevelProviderError(err),
		)
	}

	resolved := make(map[string]string, len(references))
	var failures []*errors.ProviderError
	for _, reference := range references {
		individual, ok := response.IndividualResponses[reference]
		if !ok {
			failures = append(failures, &errors.ProviderError{
				Kind:      errors.ProviderErrorOther,
				Reference: reference,
				Issue:     "1Password did not return a result for this reference",
			})
			continue
		}

		if individual.Error != nil {
			failures = append(failures, classifyResolveReferenceError(reference, *individual.Error))
			continue
		}
		if individual.Content == nil {
			failures = append(failures, &errors.ProviderError{
				Kind:      errors.ProviderErrorOther,
				Reference: reference,
				Issue:     "1Password returned an empty result for this reference",
			})
			continue
		}

		resolved[reference] = individual.Content.Secret
	}

	if len(failures) > 0 {
		return nil, &errors.ProviderResolutionError{Failures: failures}
	}

	return resolved, nil
}

// ResolveFiles resolves file references within ctx, sharing lookups per batch.
func (c *Client) ResolveFiles(ctx context.Context, references []string) (map[string][]byte, error) {
	vaults, err := retryOperation(ctx, defaultResolveAttempts, "Listing 1Password vaults", func() ([]onepassword.VaultOverview, error) {
		return c.vaults.List(ctx)
	}, shouldRetryProviderError)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.OnePasswordError(
			"Resolving 1Password files",
			"Failed to list 1Password vaults",
			classifyTopLevelProviderError(err),
		)
	}

	resolved := make(map[string][]byte, len(references))
	itemsByVault := make(map[string][]onepassword.ItemOverview)
	itemCache := make(map[string]onepassword.Item)
	var failures []*errors.ProviderError

	for _, reference := range references {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		vaultSelector, itemSelector, sectionSelector, fileSelector, parseErr := parseFileReference(reference)
		if parseErr != nil {
			failures = append(failures, &errors.ProviderError{
				Kind: errors.ProviderErrorInvalidReference, Reference: reference, Issue: parseErr.Error(),
			})
			continue
		}

		vault, failure := matchVault(reference, vaultSelector, vaults)
		if failure != nil {
			failures = append(failures, failure)
			continue
		}

		itemOverviews, ok := itemsByVault[vault.ID]
		if !ok {
			itemOverviews, err = retryOperation(ctx, defaultResolveAttempts, "Listing 1Password items", func() ([]onepassword.ItemOverview, error) {
				return c.items.List(ctx, vault.ID)
			}, shouldRetryProviderError)
			if err != nil {
				failures = append(failures, classifyFileProviderError(reference, "failed to list items", err))
				continue
			}
			itemsByVault[vault.ID] = itemOverviews
		}

		itemOverview, failure := matchItem(reference, itemSelector, itemOverviews)
		if failure != nil {
			failures = append(failures, failure)
			continue
		}

		cacheKey := vault.ID + "/" + itemOverview.ID
		item, ok := itemCache[cacheKey]
		if !ok {
			item, err = retryOperation(ctx, defaultResolveAttempts, "Reading 1Password item", func() (onepassword.Item, error) {
				return c.items.Get(ctx, vault.ID, itemOverview.ID)
			}, shouldRetryProviderError)
			if err != nil {
				failures = append(failures, classifyFileProviderError(reference, "failed to read item", err))
				continue
			}
			itemCache[cacheKey] = item
		}

		sectionID := ""
		if sectionSelector != "" {
			sectionID, failure = matchSection(reference, sectionSelector, item.Sections)
			if failure != nil {
				failures = append(failures, failure)
				continue
			}
		}
		attributes, failure := matchFile(reference, fileSelector, sectionID, sectionSelector != "", item)
		if failure != nil {
			failures = append(failures, failure)
			continue
		}

		content, readErr := retryOperation(ctx, defaultResolveAttempts, "Reading 1Password file", func() ([]byte, error) {
			return c.files.Read(ctx, vault.ID, itemOverview.ID, attributes)
		}, shouldRetryProviderError)
		if readErr != nil {
			failures = append(failures, classifyFileProviderError(reference, "failed to read file", readErr))
			continue
		}
		resolved[reference] = content
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(failures) > 0 {
		return nil, &errors.ProviderResolutionError{Failures: failures}
	}
	return resolved, nil
}

func parseFileReference(reference string) (string, string, string, string, error) {
	if !strings.HasPrefix(reference, "op://") {
		return "", "", "", "", fmt.Errorf("file reference must use op://Vault/Item/[Section/]filename")
	}
	parts := strings.Split(strings.TrimPrefix(reference, "op://"), "/")
	if len(parts) != 3 && len(parts) != 4 {
		return "", "", "", "", fmt.Errorf("file reference must contain vault, item, optional section, and filename")
	}
	decoded := make([]string, len(parts))
	for i, part := range parts {
		value, err := url.PathUnescape(part)
		if err != nil || value == "" {
			return "", "", "", "", fmt.Errorf("file reference contains an invalid or empty component")
		}
		decoded[i] = value
	}
	if len(decoded) == 4 {
		return decoded[0], decoded[1], decoded[2], decoded[3], nil
	}
	return decoded[0], decoded[1], "", decoded[2], nil
}

func matchVault(reference, selector string, vaults []onepassword.VaultOverview) (onepassword.VaultOverview, *errors.ProviderError) {
	var matches []onepassword.VaultOverview
	for _, vault := range vaults {
		if vault.ID == selector || vault.Title == selector {
			matches = append(matches, vault)
		}
	}
	if len(matches) == 0 {
		return onepassword.VaultOverview{}, &errors.ProviderError{Kind: errors.ProviderErrorMissingReference, Reference: reference, Issue: "vault not found"}
	}
	if len(matches) > 1 {
		return onepassword.VaultOverview{}, &errors.ProviderError{Kind: errors.ProviderErrorAmbiguousReference, Reference: reference, Issue: "multiple vaults match exactly"}
	}
	return matches[0], nil
}

func matchItem(reference, selector string, items []onepassword.ItemOverview) (onepassword.ItemOverview, *errors.ProviderError) {
	var matches []onepassword.ItemOverview
	for _, item := range items {
		if item.ID == selector || item.Title == selector {
			matches = append(matches, item)
		}
	}
	if len(matches) == 0 {
		return onepassword.ItemOverview{}, &errors.ProviderError{Kind: errors.ProviderErrorMissingReference, Reference: reference, Issue: "item not found"}
	}
	if len(matches) > 1 {
		return onepassword.ItemOverview{}, &errors.ProviderError{Kind: errors.ProviderErrorAmbiguousReference, Reference: reference, Issue: "multiple items match exactly"}
	}
	return matches[0], nil
}

func matchSection(reference, selector string, sections []onepassword.ItemSection) (string, *errors.ProviderError) {
	var matches []onepassword.ItemSection
	for _, section := range sections {
		if section.ID == selector || section.Title == selector {
			matches = append(matches, section)
		}
	}
	if len(matches) == 0 {
		return "", &errors.ProviderError{Kind: errors.ProviderErrorMissingReference, Reference: reference, Issue: "section not found"}
	}
	if len(matches) > 1 {
		return "", &errors.ProviderError{Kind: errors.ProviderErrorAmbiguousReference, Reference: reference, Issue: "multiple sections match exactly"}
	}
	if matches[0].ID == "" {
		return "", &errors.ProviderError{Kind: errors.ProviderErrorMissingReference, Reference: reference, Issue: "section has no ID"}
	}
	return matches[0].ID, nil
}

func matchFile(reference, selector, sectionID string, qualified bool, item onepassword.Item) (onepassword.FileAttributes, *errors.ProviderError) {
	matches := make(map[string]onepassword.FileAttributes)
	if !qualified && item.Document != nil && item.Document.Name == selector {
		matches[item.Document.ID] = *item.Document
	}
	for _, file := range item.Files {
		if file.Attributes.Name == selector && (!qualified || file.SectionID == sectionID) {
			matches[file.Attributes.ID] = file.Attributes
		}
	}
	if len(matches) == 0 {
		return onepassword.FileAttributes{}, &errors.ProviderError{Kind: errors.ProviderErrorMissingReference, Reference: reference, Issue: "file not found"}
	}
	if len(matches) > 1 {
		return onepassword.FileAttributes{}, &errors.ProviderError{Kind: errors.ProviderErrorAmbiguousReference, Reference: reference, Issue: "multiple files have this filename"}
	}
	for _, attributes := range matches {
		return attributes, nil
	}
	panic("unreachable")
}

func classifyFileProviderError(reference, operation string, err error) *errors.ProviderError {
	var rateLimited *onepassword.RateLimitExceededError
	if stderrors.As(err, &rateLimited) {
		return &errors.ProviderError{Kind: errors.ProviderErrorRateLimited, Reference: reference, Issue: "1Password rate limit exceeded", Cause: err}
	}
	return &errors.ProviderError{Kind: errors.ProviderErrorTransient, Reference: reference, Issue: operation, Cause: err}
}

func retryOperation[T any](ctx context.Context, attempts int, operation string, fn func() (T, error), shouldRetry ...func(error) bool) (T, error) {
	var zero T
	var lastErr error

	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		value, err := fn()
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if err == nil {
			return value, nil
		}

		lastErr = err
		if len(shouldRetry) > 0 && !shouldRetry[0](err) {
			break
		}
		if attempt == attempts {
			break
		}

		fmt.Fprintf(os.Stderr, "WARNING: %s attempt %d/%d failed; retrying\n", operation, attempt, attempts)
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(time.Duration(attempt) * time.Second):
		}
	}

	return zero, fmt.Errorf("%s failed after %d attempts: %w", operation, attempts, lastErr)
}

func shouldRetryProviderError(err error) bool {
	var rateLimited *onepassword.RateLimitExceededError
	return !stderrors.As(err, &rateLimited)
}

func classifyTopLevelProviderError(err error) error {
	var rateLimited *onepassword.RateLimitExceededError
	if stderrors.As(err, &rateLimited) {
		return &errors.ProviderResolutionError{Failures: []*errors.ProviderError{{
			Kind:  errors.ProviderErrorRateLimited,
			Issue: "1Password rate limit exceeded; wait for the provider reset window before retrying",
			Cause: err,
		}}}
	}
	return &errors.ProviderResolutionError{Failures: []*errors.ProviderError{{
		Kind:  errors.ProviderErrorTransient,
		Issue: err.Error(),
		Cause: err,
	}}}
}

func classifyResolveReferenceError(reference string, err onepassword.ResolveReferenceError) *errors.ProviderError {
	switch err.Type {
	case onepassword.ResolveReferenceErrorTypeVariantVaultNotFound,
		onepassword.ResolveReferenceErrorTypeVariantItemNotFound,
		onepassword.ResolveReferenceErrorTypeVariantFieldNotFound,
		onepassword.ResolveReferenceErrorTypeVariantNoMatchingSections:
		return &errors.ProviderError{Kind: errors.ProviderErrorMissingReference, Reference: reference, Issue: string(err.Type)}
	case onepassword.ResolveReferenceErrorTypeVariantParsing:
		return &errors.ProviderError{Kind: errors.ProviderErrorInvalidReference, Reference: reference, Issue: string(err.Parsing())}
	case onepassword.ResolveReferenceErrorTypeVariantTooManyVaults,
		onepassword.ResolveReferenceErrorTypeVariantTooManyItems,
		onepassword.ResolveReferenceErrorTypeVariantTooManyMatchingFields:
		return &errors.ProviderError{Kind: errors.ProviderErrorAmbiguousReference, Reference: reference, Issue: string(err.Type)}
	case onepassword.ResolveReferenceErrorTypeVariantUnsupportedFileFormat:
		return &errors.ProviderError{Kind: errors.ProviderErrorOther, Reference: reference, Issue: `unsupported file format; configure this secret with kind = "file"`}
	default:
		return &errors.ProviderError{Kind: errors.ProviderErrorOther, Reference: reference, Issue: string(err.Type)}
	}
}
