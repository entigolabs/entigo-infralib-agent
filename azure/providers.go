package azure

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources"
	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/entigolabs/entigo-infralib-agent/util"
)

const (
	providerRegisteredState     = "Registered"
	providerRegistrationTimeout = 5 * time.Minute
)

type Providers struct {
	ctx    context.Context
	client *armresources.ProvidersClient
}

func NewProviders(ctx context.Context, credential azcore.TokenCredential, subscriptionId string) (*Providers, error) {
	client, err := armresources.NewProvidersClient(subscriptionId, credential, nil)
	if err != nil {
		return nil, err
	}
	return &Providers{ctx: ctx, client: client}, nil
}

// Register only registers the namespaces that aren't registered yet, so identities without
// subscription wide permissions can run after bootstrap has registered them.
func (p *Providers) Register(namespaces []string) error {
	var registering []string
	for _, namespace := range namespaces {
		provider, err := p.client.Get(p.ctx, namespace, nil)
		if isAuthorizationFailed(err) {
			slog.Warn(common.PrefixWarning(fmt.Sprintf("Not allowed to get resource provider %s, assuming it's registered", namespace)))
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to get resource provider %s: %w", namespace, err)
		}
		if isRegistered(provider.Provider) {
			continue
		}
		log.Printf("Registering resource provider %s\n", namespace)
		if _, err = p.client.Register(p.ctx, namespace, nil); err != nil {
			return fmt.Errorf("failed to register resource provider %s: %w", namespace, err)
		}
		registering = append(registering, namespace)
	}
	for _, namespace := range registering {
		if err := p.waitRegistered(namespace); err != nil {
			return err
		}
	}
	return nil
}

func (p *Providers) waitRegistered(namespace string) error {
	deadline := time.Now().Add(providerRegistrationTimeout)
	for {
		provider, err := p.client.Get(p.ctx, namespace, nil)
		if err != nil {
			return fmt.Errorf("failed to get resource provider %s: %w", namespace, err)
		}
		if isRegistered(provider.Provider) {
			log.Printf("Resource provider %s registered\n", namespace)
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("resource provider %s is not registered after %s", namespace, providerRegistrationTimeout)
		}
		if err = util.Sleep(p.ctx, pollInterval); err != nil {
			return err
		}
	}
}

func isRegistered(provider armresources.Provider) bool {
	return provider.RegistrationState != nil && *provider.RegistrationState == providerRegisteredState
}
