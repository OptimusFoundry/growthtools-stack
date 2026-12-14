package secrets

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

//go:generate mockgen -source=kms.go -destination=mocks/mock_kms_api.go -package=mocks KMSAPI
type KMSAPI interface {
	GenerateDataKey(ctx context.Context, in *kms.GenerateDataKeyInput, optFns ...func(*kms.Options)) (*kms.GenerateDataKeyOutput, error)
	Decrypt(ctx context.Context, in *kms.DecryptInput, optFns ...func(*kms.Options)) (*kms.DecryptOutput, error)
}

type KMSCipher struct {
	client KMSAPI
	keyID  string
}

func NewKMS(client KMSAPI, keyID string) (*KMSCipher, error) {
	if client == nil || keyID == "" {
		return nil, ErrNotConfigured
	}
	return &KMSCipher{client: client, keyID: keyID}, nil
}

func (c *KMSCipher) Encrypt(ctx context.Context, plaintext []byte) ([]byte, error) {
	out, err := c.client.GenerateDataKey(ctx, &kms.GenerateDataKeyInput{
		KeyId:   aws.String(c.keyID),
		KeySpec: kmstypes.DataKeySpecAes256,
	})
	if err != nil {
		return nil, fmt.Errorf("secrets: kms generate data key: %w", err)
	}
	if out == nil {
		return nil, ErrMalformed
	}
	defer zero(out.Plaintext)

	if len(out.Plaintext) != keySize {
		return nil, ErrInvalidKey
	}
	edk := out.CiphertextBlob
	if len(edk) > math.MaxUint16 {
		return nil, ErrMalformed
	}

	body, err := seal(out.Plaintext, plaintext)
	if err != nil {
		return nil, err
	}

	sealed := make([]byte, 0, 1+2+len(edk)+len(body))
	sealed = append(sealed, versionKMS)
	sealed = binary.BigEndian.AppendUint16(sealed, uint16(len(edk)))
	sealed = append(sealed, edk...)
	return append(sealed, body...), nil
}

func (c *KMSCipher) Decrypt(ctx context.Context, sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, ErrMalformed
	}
	if sealed[0] != versionKMS {
		return nil, ErrCipherMismatch
	}
	if len(sealed) < 3 {
		return nil, ErrMalformed
	}
	edkLen := int(binary.BigEndian.Uint16(sealed[1:3]))
	rest := sealed[3:]
	if edkLen > len(rest) {
		return nil, ErrMalformed
	}
	edk, body := rest[:edkLen], rest[edkLen:]
	if len(body) < nonceSize+tagSize {
		return nil, ErrMalformed
	}

	out, err := c.client.Decrypt(ctx, &kms.DecryptInput{
		CiphertextBlob: edk,
		KeyId:          aws.String(c.keyID),
	})
	if err != nil {
		return nil, fmt.Errorf("secrets: kms decrypt: %w", err)
	}
	if out == nil {
		return nil, ErrMalformed
	}
	defer zero(out.Plaintext)

	if len(out.Plaintext) != keySize {
		return nil, ErrInvalidKey
	}
	return open(out.Plaintext, body)
}
