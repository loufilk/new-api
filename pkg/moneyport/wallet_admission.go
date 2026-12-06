package moneyport

import "errors"

// ErrWalletAdmissionUnavailable is not a balance error and grants no fallback
// to an unqualified factory. Ordinary Create retains its existing behavior.
var ErrWalletAdmissionUnavailable = errors.New("moneyport: qualified wallet admission is unavailable")

// WalletAdmissionCheck is supplied only by the trusted, build-time wallet
// composition. It must check the concrete built-in type, exact original object,
// and immutable construction identity without I/O or mutation. A source string,
// optional capability, reflection name, or extension self-attestation is not a
// qualification. This is NOT a plugin registration point.
type WalletAdmissionCheck func(expected FactoryRequest, original, current FundingSource) bool

type walletAdmissionBinding struct {
	factory FundingFactory
	check   WalletAdmissionCheck
}

// WalletAdmissionProof binds one constructed object to its frozen registry.
// Its private fields cannot be supplied by a caller. It proves composition
// identity only: it is NOT permission to reserve, debit, send, retry or refund,
// and it does not certify the quote, Key, schema, policy or all-writer barrier.
type WalletAdmissionProof struct {
	registry *FactoryRegistry
	binding  *walletAdmissionBinding
	original FundingSource
	request  FactoryRequest
}

// RegisterWalletAdmissionFactory atomically registers the ordinary wallet
// factory and its one dedicated qualification binding before Freeze. It must
// be called by the trusted wallet module, not by request or plugin code. There
// are no named/custom qualifications, runtime replacements or post-registration
// upgrade of an arbitrary factory. Plain Register(wallet, ...) remains valid
// for legacy use but can never produce a WalletAdmissionProof.
func (r *FactoryRegistry) RegisterWalletAdmissionFactory(factory FundingFactory, check WalletAdmissionCheck) error {
	if check == nil {
		return ErrWalletAdmissionUnavailable
	}
	return r.register(SourceWallet, factory, &walletAdmissionBinding{factory: factory, check: check})
}

// CreateWalletForAccountAdmission calls the exact frozen wallet factory once.
// The verifier receives defensive copies and validates the object that is
// returned to the caller, not a separately constructed specimen.
func (r *FactoryRegistry) CreateWalletForAccountAdmission(request FactoryRequest) (FundingSource, *WalletAdmissionProof, error) {
	if r == nil || request.UserID <= 0 || request.RequestID == "" || request.Amount <= 0 {
		return nil, nil, ErrWalletAdmissionUnavailable
	}
	r.mu.RLock()
	binding, frozen := r.walletAdmission, r.frozen
	r.mu.RUnlock()
	if !frozen || binding == nil || binding.factory == nil || binding.check == nil {
		return nil, nil, ErrWalletAdmissionUnavailable
	}
	expected := request.Clone()
	funding, err := binding.factory.Create(expected.Clone())
	if err != nil || funding == nil || !binding.check(expected.Clone(), funding, funding) {
		return nil, nil, ErrWalletAdmissionUnavailable
	}
	if normalizeSource(funding.Source()) != SourceWallet {
		return nil, nil, ErrWalletAdmissionUnavailable
	}
	proof := &WalletAdmissionProof{registry: r, binding: binding, original: funding, request: expected}
	return funding, proof, nil
}

// CheckWalletAccountAdmission rechecks the exact instance and original
// construction facts through the SAME frozen composition. A different registry,
// zero proof, substituted object or identity mutation is refused. The caller
// must retain this proof alongside its original billing owner, never a boolean.
func (r *FactoryRegistry) CheckWalletAccountAdmission(proof *WalletAdmissionProof, funding FundingSource) error {
	if r == nil || proof == nil || proof.registry != r || proof.original == nil || funding == nil {
		return ErrWalletAdmissionUnavailable
	}
	r.mu.RLock()
	binding, frozen := r.walletAdmission, r.frozen
	r.mu.RUnlock()
	if !frozen || binding == nil || proof.binding != binding || binding.check == nil ||
		!binding.check(proof.request.Clone(), proof.original, funding) {
		return ErrWalletAdmissionUnavailable
	}
	return nil
}
