package wallet

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/stretchr/testify/require"
)

type admissionWrappedFunding struct{ *Funding }

func admissionFundingRequest() moneyport.FactoryRequest {
	return moneyport.FactoryRequest{UserID: 17, RequestID: "wallet-admission", BillingModel: "test-model", Amount: 20, AccountOrder: []string{"reward", "paid"}}
}

func TestWalletAdmissionComposesCanonicalObjectWithoutDatabase(t *testing.T) {
	reg := moneyport.NewFactoryRegistry()
	require.NoError(t, RegisterFundingFactory(reg))
	_, _, err := reg.CreateWalletForAccountAdmission(admissionFundingRequest())
	require.ErrorIs(t, err, moneyport.ErrWalletAdmissionUnavailable)
	require.NoError(t, reg.Freeze())
	request := admissionFundingRequest()
	source, proof, err := reg.CreateWalletForAccountAdmission(request)
	require.NoError(t, err)
	funding, ok := source.(*Funding)
	require.True(t, ok)
	require.NoError(t, reg.CheckWalletAccountAdmission(proof, source))
	request.AccountOrder[0] = "bonus"
	require.NoError(t, reg.CheckWalletAccountAdmission(proof, source), "caller slice mutation must not change the pinned facts")
	require.Equal(t, []model.LedgerAccount{model.AccountReward, model.AccountPaid}, funding.debitOrder)
	// A later committed receipt does not change the construction identity.
	// No ledger method, SQL or network call is made in this source-only unit.
	funding.consumed = 20
	funding.debitShares = map[model.LedgerAccount]int{model.AccountPaid: 20}
	require.NoError(t, reg.CheckWalletAccountAdmission(proof, source))
}

func TestWalletAdmissionRejectsSubstitutionAndIdentityMutation(t *testing.T) {
	reg := moneyport.NewFactoryRegistry()
	require.NoError(t, RegisterFundingFactory(reg))
	require.NoError(t, reg.Freeze())
	source, proof, err := reg.CreateWalletForAccountAdmission(admissionFundingRequest())
	require.NoError(t, err)
	funding := source.(*Funding)
	other, err := NewFunding(admissionFundingRequest())
	require.NoError(t, err)
	for _, replacement := range []moneyport.FundingSource{other, &admissionWrappedFunding{Funding: funding}, (*Funding)(nil), nil} {
		require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, replacement), moneyport.ErrWalletAdmissionUnavailable)
	}
	funding.userID++
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, source), moneyport.ErrWalletAdmissionUnavailable)
	funding.userID--
	funding.requestID = "replaced"
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, source), moneyport.ErrWalletAdmissionUnavailable)
	funding.requestID = "wallet-admission"
	funding.debitOrder[0] = model.AccountBonus
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, source), moneyport.ErrWalletAdmissionUnavailable)
	funding.debitOrder[0] = model.AccountReward
	require.NoError(t, reg.CheckWalletAccountAdmission(proof, source))
	funding.debitOrder = append(funding.debitOrder, model.AccountBonus)
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, source), moneyport.ErrWalletAdmissionUnavailable)
}

func TestWalletAdmissionDoesNotQualifyOrdinaryAlternateFactory(t *testing.T) {
	reg := moneyport.NewFactoryRegistry()
	require.NoError(t, reg.Register(moneyport.SourceWallet, moneyport.FundingFactoryFunc(func(request moneyport.FactoryRequest) (moneyport.FundingSource, error) {
		return NewFunding(request)
	})))
	require.Error(t, RegisterFundingFactory(reg), "cannot retrofit a qualification to an arbitrary registration")
	require.NoError(t, reg.Freeze())
	legacy, err := reg.Create(moneyport.SourceWallet, admissionFundingRequest())
	require.NoError(t, err)
	require.IsType(t, &Funding{}, legacy)
	source, proof, err := reg.CreateWalletForAccountAdmission(admissionFundingRequest())
	require.ErrorIs(t, err, moneyport.ErrWalletAdmissionUnavailable)
	require.Nil(t, source)
	require.Nil(t, proof)
}

func TestWalletAdmissionConstructorFailureHasNoProof(t *testing.T) {
	reg := moneyport.NewFactoryRegistry()
	require.NoError(t, RegisterFundingFactory(reg))
	require.NoError(t, reg.Freeze())
	request := admissionFundingRequest()
	request.AccountOrder = []string{"unknown account"}
	source, proof, err := reg.CreateWalletForAccountAdmission(request)
	require.ErrorIs(t, err, moneyport.ErrWalletAdmissionUnavailable)
	require.Nil(t, source)
	require.Nil(t, proof)
}
