package moneyport

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Synthetic test composition only. The real concrete-type check lives in wallet.
func walletAdmissionTestCheck(expected FactoryRequest, original, current FundingSource) bool {
	a, okA := original.(*factoryTestFunding)
	b, okB := current.(*factoryTestFunding)
	return okA && okB && a != nil && a == b && expected.UserID == 7 && expected.RequestID == "selected"
}

func walletAdmissionTestRequest() FactoryRequest {
	return FactoryRequest{UserID: 7, RequestID: "selected", BillingModel: "m", Amount: 5, AccountOrder: []string{"paid"}}
}

func TestWalletAdmissionRequiresDedicatedFrozenComposition(t *testing.T) {
	reg := NewFactoryRegistry()
	calls := 0
	require.NoError(t, reg.Register(SourceWallet, FundingFactoryFunc(func(FactoryRequest) (FundingSource, error) {
		calls++
		return &factoryTestFunding{source: SourceWallet}, nil
	})))
	_, proof, err := reg.CreateWalletForAccountAdmission(walletAdmissionTestRequest())
	require.ErrorIs(t, err, ErrWalletAdmissionUnavailable)
	require.Nil(t, proof)
	require.NoError(t, reg.Freeze())
	_, proof, err = reg.CreateWalletForAccountAdmission(walletAdmissionTestRequest())
	require.ErrorIs(t, err, ErrWalletAdmissionUnavailable)
	require.Nil(t, proof)
	require.Zero(t, calls, "unqualified factory must not be called")
	_, err = reg.Create(SourceWallet, walletAdmissionTestRequest())
	require.NoError(t, err)
	require.Equal(t, 1, calls, "legacy Create remains available")
}

func TestWalletAdmissionRegistrationIsAtomicAndWriteOnce(t *testing.T) {
	factory := FundingFactoryFunc(func(FactoryRequest) (FundingSource, error) {
		return &factoryTestFunding{source: SourceWallet}, nil
	})
	reg := NewFactoryRegistry()
	require.ErrorIs(t, reg.RegisterWalletAdmissionFactory(factory, nil), ErrWalletAdmissionUnavailable)
	require.NoError(t, reg.Register(SourceWallet, factory), "nil verifier must not claim wallet registration")
	require.Error(t, reg.RegisterWalletAdmissionFactory(factory, walletAdmissionTestCheck))
	require.Nil(t, reg.walletAdmission, "ordinary factory cannot be upgraded after registration")
	require.NoError(t, reg.Freeze())
	require.ErrorIs(t, reg.RegisterWalletAdmissionFactory(factory, walletAdmissionTestCheck), ErrFactoryRegistryFrozen)

	qualified := NewFactoryRegistry()
	require.NoError(t, qualified.RegisterWalletAdmissionFactory(factory, walletAdmissionTestCheck))
	require.Error(t, qualified.Register(SourceWallet, factory))
	require.NoError(t, qualified.Freeze())
	require.ErrorIs(t, qualified.RegisterWalletAdmissionFactory(factory, walletAdmissionTestCheck), ErrFactoryRegistryFrozen)
	require.Error(t, (*FactoryRegistry)(nil).RegisterWalletAdmissionFactory(factory, walletAdmissionTestCheck))
}

func TestWalletAdmissionProofPinsRegistryAndExactObject(t *testing.T) {
	newRegistry := func() *FactoryRegistry {
		reg := NewFactoryRegistry()
		require.NoError(t, reg.RegisterWalletAdmissionFactory(FundingFactoryFunc(func(FactoryRequest) (FundingSource, error) {
			return &factoryTestFunding{source: SourceWallet}, nil
		}), walletAdmissionTestCheck))
		require.NoError(t, reg.Freeze())
		return reg
	}
	reg := newRegistry()
	request := walletAdmissionTestRequest()
	funding, proof, err := reg.CreateWalletForAccountAdmission(request)
	require.NoError(t, err)
	require.NoError(t, reg.CheckWalletAccountAdmission(proof, funding))
	request.AccountOrder[0] = "bonus"
	require.Equal(t, "paid", proof.request.AccountOrder[0])
	require.ErrorIs(t, newRegistry().CheckWalletAccountAdmission(proof, funding), ErrWalletAdmissionUnavailable)
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(nil, funding), ErrWalletAdmissionUnavailable)
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(&WalletAdmissionProof{}, funding), ErrWalletAdmissionUnavailable)
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, &factoryTestFunding{source: SourceWallet}), ErrWalletAdmissionUnavailable)
	ordinary, err := reg.Create(SourceWallet, walletAdmissionTestRequest())
	require.NoError(t, err)
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, ordinary), ErrWalletAdmissionUnavailable)
	var typedNil *factoryTestFunding
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, typedNil), ErrWalletAdmissionUnavailable)
	require.ErrorIs(t, (*FactoryRegistry)(nil).CheckWalletAccountAdmission(proof, funding), ErrWalletAdmissionUnavailable)
}

func TestWalletAdmissionRejectsBeforeFactoryAndReturnsNoProofOnFailure(t *testing.T) {
	calls := 0
	reg := NewFactoryRegistry()
	require.NoError(t, reg.RegisterWalletAdmissionFactory(FundingFactoryFunc(func(FactoryRequest) (FundingSource, error) {
		calls++
		return &factoryTestFunding{source: SourceWallet}, nil
	}), walletAdmissionTestCheck))
	_, proof, err := reg.CreateWalletForAccountAdmission(walletAdmissionTestRequest())
	require.ErrorIs(t, err, ErrWalletAdmissionUnavailable)
	require.Nil(t, proof)
	require.NoError(t, reg.Freeze())
	for _, request := range []FactoryRequest{{}, {UserID: 7, RequestID: "selected"}, {UserID: 7, Amount: 5}, {RequestID: "selected", Amount: 5}} {
		funding, proof, err := reg.CreateWalletForAccountAdmission(request)
		require.ErrorIs(t, err, ErrWalletAdmissionUnavailable)
		require.Nil(t, funding)
		require.Nil(t, proof)
	}
	require.Zero(t, calls)
	for name, factory := range map[string]FundingFactory{
		"error":     FundingFactoryFunc(func(FactoryRequest) (FundingSource, error) { return nil, errors.New("private constructor error") }),
		"nil":       FundingFactoryFunc(func(FactoryRequest) (FundingSource, error) { return nil, nil }),
		"typed nil": FundingFactoryFunc(func(FactoryRequest) (FundingSource, error) { return (*factoryTestFunding)(nil), nil }),
		"wrong source": FundingFactoryFunc(func(FactoryRequest) (FundingSource, error) {
			return &factoryTestFunding{source: SourceSubscription}, nil
		}),
	} {
		t.Run(name, func(t *testing.T) {
			reg := NewFactoryRegistry()
			require.NoError(t, reg.RegisterWalletAdmissionFactory(factory, walletAdmissionTestCheck))
			require.NoError(t, reg.Freeze())
			funding, proof, err := reg.CreateWalletForAccountAdmission(walletAdmissionTestRequest())
			require.ErrorIs(t, err, ErrWalletAdmissionUnavailable)
			require.Nil(t, funding)
			require.Nil(t, proof)
			require.NotContains(t, err.Error(), "private constructor error")
		})
	}
}

func TestWalletAdmissionClonesVerifierInputAndLeavesLegacyPathUntouched(t *testing.T) {
	factoryCalls, checkCalls := 0, 0
	reg := NewFactoryRegistry()
	require.NoError(t, reg.RegisterWalletAdmissionFactory(FundingFactoryFunc(func(request FactoryRequest) (FundingSource, error) {
		factoryCalls++
		request.AccountOrder[0] = "factory mutation"
		return &factoryTestFunding{source: SourceWallet}, nil
	}), func(expected FactoryRequest, original, current FundingSource) bool {
		checkCalls++
		assert.Equal(t, "paid", expected.AccountOrder[0])
		expected.AccountOrder[0] = "verifier mutation"
		return walletAdmissionTestCheck(expected, original, current)
	}))
	require.NoError(t, reg.Freeze())
	request := walletAdmissionTestRequest()
	_, err := reg.Create(SourceWallet, request)
	require.NoError(t, err)
	require.Zero(t, checkCalls, "ordinary callers must not execute qualification")
	funding, proof, err := reg.CreateWalletForAccountAdmission(request)
	require.NoError(t, err)
	require.NoError(t, reg.CheckWalletAccountAdmission(proof, funding))
	require.Equal(t, 2, factoryCalls)
	require.Equal(t, 2, checkCalls)
	require.Equal(t, "paid", request.AccountOrder[0])
	require.Equal(t, "paid", proof.request.AccountOrder[0])
}
