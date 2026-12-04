package moduleauthority

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// QueueBroker asks the workload listener to assign a tenant from ready work in
// a queue its caller may consume. Each assignment owns its own refresh cache.
type QueueBroker struct{ client *Client }

// NewQueueBroker authenticates a shared or dedicated worker using its projected
// credential. Accounts chooses a tenant based on the installation and work.
func NewQueueBroker(gateway Gateway, prefix string, token ProjectedTokenSource, allowInsecureHTTP bool) (*QueueBroker, error) {
	client, err := newClient(Seams{Gateway: gateway, AllowInsecureHTTP: allowInsecureHTTP}, Credentials{Prefix: prefix, Token: token})
	if err != nil {
		return nil, err
	}
	return &QueueBroker{client: client}, nil
}

// QueueAssignment holds a capability for one organization. Refresh always
// requests this same organization, even if more work arrives elsewhere.
type QueueAssignment struct{ client *Client }

// OrganizationID identifies the tenant the authenticated host assigned.
func (a *QueueAssignment) OrganizationID() string { return a.client.credentials.OrganizationID }

// Token presents the capability or refreshes it for this assignment.
func (a *QueueAssignment) Token(ctx context.Context) (string, error) {
	return a.client.ModuleWorkContext(ctx)
}

// Invalidate drops a rejected token for this assignment only.
func (a *QueueAssignment) Invalidate(token string) { a.client.InvalidateModuleWorkContext(token) }

// Next returns nil, nil for a successful idle poll. It never caches idle state
// or reuses a prior organization's assignment for a new poll.
func (b *QueueBroker) Next(ctx context.Context, queue string) (*QueueAssignment, error) {
	if queue == "" {
		return nil, ErrInvalidExchange
	}
	c := b.client
	token, err := c.credentials.projectedToken()
	if err != nil {
		return nil, err
	}
	var issued workContextResponse
	err = c.broker.post(ctx, workContextPath, token, workContextRequest{Prefix: c.credentials.Prefix, Queue: queue}, &issued)
	if err != nil {
		var be *BrokerError
		if errors.As(err, &be) && be.StatusCode == http.StatusNoContent {
			return nil, nil
		}
		return nil, fmt.Errorf("module authority: assign queued work: %w", brokerRefusal(err))
	}
	if issued.Queue != queue {
		return nil, fmt.Errorf("%w: broker did not confirm queue assignment", ErrInvalidCapability)
	}
	grant, err := c.validateModuleContext(issued)
	if err != nil {
		return nil, err
	}
	credentials := c.credentials
	credentials.OrganizationID = issued.Tenant
	assigned := &Client{broker: c.broker, credentials: credentials, now: c.now, refreshSkew: c.refreshSkew, module: grant.Token, expiresAt: grant.ExpiresAt}
	return &QueueAssignment{client: assigned}, nil
}
