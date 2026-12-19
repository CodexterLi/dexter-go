package blockchain

import (
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
)

// PaymentContract wraps interaction with the Payment contract.
type PaymentContract struct {
	address common.Address
	abi     abi.ABI
}

// PaymentMadeEvent is the decoded PaymentMade event.
type PaymentMadeEvent struct {
	OrderID   string         `abi:"orderId"`
	User      common.Address `abi:"user"`
	Amount    *big.Int       `abi:"amount"`
	Timestamp *big.Int       `abi:"timestamp"`
}

// PaymentContractABI is the Payment contract ABI (only the events we need).
const PaymentContractABI = `[
	{
		"anonymous": false,
		"inputs": [
			{
				"indexed": false,
				"internalType": "string",
				"name": "orderId",
				"type": "string"
			},
			{
				"indexed": false,
				"internalType": "address",
				"name": "user",
				"type": "address"
			},
			{
				"indexed": false,
				"internalType": "uint256",
				"name": "amount",
				"type": "uint256"
			},
			{
				"indexed": false,
				"internalType": "uint256",
				"name": "timestamp",
				"type": "uint256"
			}
		],
		"name": "PaymentMade",
		"type": "event"
	}
]`

// NewPaymentContract creates a Payment contract instance.
func NewPaymentContract(contractAddress string) (*PaymentContract, error) {
	address := common.HexToAddress(contractAddress)

	// Parse the ABI
	contractABI, err := abi.JSON(strings.NewReader(PaymentContractABI))
	if err != nil {
		return nil, err
	}

	return &PaymentContract{
		address: address,
		abi:     contractABI,
	}, nil
}

// GetAddress returns the contract address.
func (p *PaymentContract) GetAddress() common.Address {
	return p.address
}

// GetABI returns the contract ABI.
func (p *PaymentContract) GetABI() abi.ABI {
	return p.abi
}

// ParsePaymentMadeEvent decodes a PaymentMade event from raw log data.
func (p *PaymentContract) ParsePaymentMadeEvent(data []byte) (*PaymentMadeEvent, error) {
	event := &PaymentMadeEvent{}

	err := p.abi.UnpackIntoInterface(event, "PaymentMade", data)
	if err != nil {
		return nil, err
	}

	return event, nil
}
