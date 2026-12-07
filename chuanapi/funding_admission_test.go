package chuanapi

import (
	"testing"

	walletmodule "github.com/QuantumNous/new-api/modules/chuanapi/wallet"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/stretchr/testify/require"
)

func TestCompositionBindsCanonicalWalletAdmissionFactory(t *testing.T) {
	reg := moneyport.NewFactoryRegistry()
	require.NoError(t, RegisterFundingFactories(reg))
	require.NoError(t, reg.Freeze())
	request := moneyport.FactoryRequest{UserID: 9, RequestID: "composition-admission", Amount: 1, AccountOrder: []string{"paid"}}
	source, proof, err := reg.CreateWalletForAccountAdmission(request)
	require.NoError(t, err)
	require.IsType(t, &walletmodule.Funding{}, source)
	require.NoError(t, reg.CheckWalletAccountAdmission(proof, source))
	legacy, err := reg.Create(moneyport.SourceWallet, request)
	require.NoError(t, err)
	require.IsType(t, &walletmodule.Funding{}, legacy)
	require.ErrorIs(t, reg.CheckWalletAccountAdmission(proof, legacy), moneyport.ErrWalletAdmissionUnavailable)
	require.ErrorIs(t, RegisterFundingFactories(reg), moneyport.ErrFactoryRegistryFrozen)
}
