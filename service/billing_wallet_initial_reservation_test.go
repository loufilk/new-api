package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type initialWalletWrappedSource struct {
	FundingSource
	transactionalReservationFunding
	called, hydrated int
}

func (f *initialWalletWrappedSource) PreConsumeInTx(tx *gorm.DB, amount int) (moneyport.SettlementResult, error) {
	f.called++
	return f.transactionalReservationFunding.PreConsumeInTx(tx, amount)
}

func (f *initialWalletWrappedSource) ApplyReservationResult(amount int, result moneyport.SettlementResult) {
	f.hydrated++
	f.transactionalReservationFunding.ApplyReservationResult(amount, result)
}

func TestInitialWalletServiceRejectsUnprovedComposition(t *testing.T) {
	for _, mode := range []string{"missing_proof", "zero_proof", "reconstructed_object", "wrapper",
		"different_request", "different_key", "changed_quote"} {
		t.Run(mode, func(t *testing.T) {
			c, info, policy := accountAdmissionServiceFixture()
			selection, err := bindBillingAccountAdmissionSelection(c, info, 20, policy)
			require.NoError(t, err)
			request, err := selection.walletFactoryRequest([]string{"reward", "paid"})
			require.NoError(t, err)
			funding, proof, err := createAccountAdmissionWallet(request)
			require.NoError(t, err)
			selection.fundingProof = proof
			pin := selection.authorization
			s := &BillingSession{relayInfo: info, funding: funding, billingIdentity: &pin, accountAdmission: selection}
			require.NoError(t, s.validateBillingAccountAdmissionSelection())
			var wrapper *initialWalletWrappedSource
			target := 20
			switch mode {
			case "missing_proof":
				selection.fundingProof = nil
			case "zero_proof":
				selection.fundingProof = &moneyport.WalletAdmissionProof{}
			case "reconstructed_object":
				s.funding, err = createFundingSource(BillingSourceWallet, request)
				require.NoError(t, err)
			case "wrapper":
				wrapper = &initialWalletWrappedSource{FundingSource: funding, transactionalReservationFunding: funding.(transactionalReservationFunding)}
				s.funding = wrapper
			case "different_request":
				info.RequestId += "-replacement"
			case "different_key":
				info.TokenKey = "synthetic-replaced-key"
			case "changed_quote":
				target++
			}
			owner, attempt, balance, err := s.reserveInitialWalletWithAccountAdmission(t.Context(), target)
			require.ErrorIs(t, err, model.ErrBillingAccountAdmissionUnavailable)
			assert.Empty(t, owner)
			assert.Empty(t, attempt)
			assert.Zero(t, balance)
			assert.Zero(t, s.preConsumedQuota)
			assert.Empty(t, funding.(moneyport.FundingReceipt).Receipt())
			if wrapper != nil {
				assert.Zero(t, wrapper.called)
				assert.Zero(t, wrapper.hydrated)
			}
		})
	}
}
