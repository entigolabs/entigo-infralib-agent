package util

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/entigolabs/entigo-infralib-agent/model"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

const tokenExpiry = 5 * time.Minute

var ErrOAuthToken = errors.New("failed to get oauth2 token")

func GetTokenSource(ctx context.Context, auth *model.ApiOauth, client *http.Client) (oauth2.TokenSource, error) {
	if auth == nil {
		return nil, nil
	}
	if client != nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	}
	config := clientcredentials.Config{
		ClientID:     auth.ClientId,
		ClientSecret: auth.ClientSecret,
		TokenURL:     auth.TokenURL,
		Scopes:       auth.Scopes,
	}
	tokenSource := oauth2.ReuseTokenSourceWithExpiry(nil, config.TokenSource(ctx), tokenExpiry)
	if _, err := tokenSource.Token(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOAuthToken, err)
	}
	return tokenSource, nil
}
