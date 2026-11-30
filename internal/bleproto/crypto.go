package bleproto

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

// Tamanhos fixos dos envelopes E2EE (§4.3).
const (
	VotePlaintextSize  = 21 // token(4) + kind(1) + votee_id(4) + receipt_nonce(8) + reserved(4)
	VotePayloadSize    = 4 + 32 + VotePlaintextSize + chacha20poly1305.Overhead // 73B
	VotePacketSize     = HeaderSize + VotePayloadSize                           // 87B

	TokenPlaintextSize = 12 // token(4) + receipt_nonce(8)
	TokenPayloadSize   = 32 + TokenPlaintextSize + chacha20poly1305.Overhead // 60B
	TokenPacketSize    = HeaderSize + TokenPayloadSize                       // 74B
)

// BoardKeys concentra o par de chaves efêmero da Mesa para uma sessão BLE (§2.1).
type BoardKeys struct {
	SignPriv   ed25519.PrivateKey
	SignPub    [32]byte
	EncPriv    *ecdh.PrivateKey
	EncPub     [32]byte
	ElectionID [4]byte
	SAS        uint16
}

// GenerateBoardKeys cria um par Ed25519 + X25519 novo usando crypto/rand.
func GenerateBoardKeys() (*BoardKeys, error) {
	var signSeed, encSeed [32]byte
	if _, err := io.ReadFull(rand.Reader, signSeed[:]); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rand.Reader, encSeed[:]); err != nil {
		return nil, err
	}
	return BoardKeysFromSeeds(signSeed, encSeed)
}

// BoardKeysFromSeeds constrói BoardKeys determinísticos a partir de duas
// sementes de 32 bytes (usado em persistência de sessão e vetores de teste).
func BoardKeysFromSeeds(signSeed, encSeed [32]byte) (*BoardKeys, error) {
	signPriv := ed25519.NewKeyFromSeed(signSeed[:])
	encPriv, err := ecdh.X25519().NewPrivateKey(encSeed[:])
	if err != nil {
		return nil, fmt.Errorf("chave X25519 inválida: %w", err)
	}
	k := &BoardKeys{
		SignPriv: signPriv,
		EncPriv:  encPriv,
	}
	copy(k.SignPub[:], signPriv.Public().(ed25519.PublicKey))
	copy(k.EncPub[:], encPriv.PublicKey().Bytes())
	k.ElectionID = ComputeElectionID(k.SignPub, k.EncPub)
	k.SAS = ComputeSAS(k.SignPub, k.EncPub)
	return k, nil
}

// PairingURI devolve a URI do QR Code de pareamento da Mesa.
func (k *BoardKeys) PairingURI() string {
	return EncodePairingURI(k.SignPub, k.EncPub)
}

// LocalName devolve o nome curto de Advertising BLE desta sessão.
func (k *BoardKeys) LocalName() string {
	return LocalName(k.ElectionID)
}

// signWithDomain assina (domain || msg) com Ed25519. A concatenação explícita
// permite implementação idêntica em Go, Swift CryptoKit e Android.
func signWithDomain(priv ed25519.PrivateKey, domain string, msg []byte) [ed25519.SignatureSize]byte {
	buf := make([]byte, len(domain)+len(msg))
	copy(buf, domain)
	copy(buf[len(domain):], msg)
	sig := ed25519.Sign(priv, buf)
	var out [ed25519.SignatureSize]byte
	copy(out[:], sig)
	return out
}

func verifyWithDomain(pub [32]byte, domain string, msg, sig []byte) bool {
	if len(sig) != ed25519.SignatureSize {
		return false
	}
	buf := make([]byte, len(domain)+len(msg))
	copy(buf, domain)
	copy(buf[len(domain):], msg)
	return ed25519.Verify(ed25519.PublicKey(pub[:]), buf, sig)
}

// ReceiptID deriva os 8 bytes públicos de recibo a partir do receipt_nonce
// aleatório gerado pelo votante (§4.3).
func ReceiptID(nonce [8]byte) [8]byte {
	h := sha256.New()
	h.Write([]byte(DomainReciboHash))
	h.Write(nonce[:])
	var out [8]byte
	copy(out[:], h.Sum(nil)[:8])
	return out
}

// deriveEnvelopeKey deriva a chave simétrica ChaCha20-Poly1305 (32B) e o AAD
// compartilhados entre remetente (votante) e destinatário (Mesa).
func deriveEnvelopeKey(shared []byte, electionID [4]byte, roundID uint32, domain string, ephPub []byte) (key []byte, aad []byte, err error) {
	var salt [8]byte
	copy(salt[:4], electionID[:])
	binary.BigEndian.PutUint32(salt[4:8], roundID)

	key, err = hkdf.Key(sha256.New, shared, salt[:], domain, chacha20poly1305.KeySize)
	if err != nil {
		return nil, nil, err
	}
	aad = make([]byte, 0, len(domain)+len(salt)+len(ephPub))
	aad = append(aad, domain...)
	aad = append(aad, salt[:]...)
	aad = append(aad, ephPub...)
	return key, aad, nil
}

func sealAEAD(encPub [32]byte, electionID [4]byte, roundID uint32, domain string, plaintext []byte, ephPriv *ecdh.PrivateKey) (ephPub [32]byte, ct []byte, err error) {
	peerPub, err := ecdh.X25519().NewPublicKey(encPub[:])
	if err != nil {
		return ephPub, nil, fmt.Errorf("%w: %v", ErrCriptografia, err)
	}
	if ephPriv == nil {
		ephPriv, err = ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return ephPub, nil, err
		}
	}
	shared, err := ephPriv.ECDH(peerPub)
	if err != nil {
		return ephPub, nil, fmt.Errorf("%w: %v", ErrCriptografia, err)
	}
	copy(ephPub[:], ephPriv.PublicKey().Bytes())

	key, aad, err := deriveEnvelopeKey(shared, electionID, roundID, domain, ephPub[:])
	if err != nil {
		return ephPub, nil, err
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return ephPub, nil, err
	}
	var nonce [chacha20poly1305.NonceSize]byte // 12 zeros (chave efêmera única por envio)
	ct = aead.Seal(nil, nonce[:], plaintext, aad)
	return ephPub, ct, nil
}

func openAEAD(encPriv *ecdh.PrivateKey, electionID [4]byte, roundID uint32, domain string, ephPub [32]byte, ct []byte) ([]byte, error) {
	peerPub, err := ecdh.X25519().NewPublicKey(ephPub[:])
	if err != nil {
		return nil, ErrCriptografia
	}
	shared, err := encPriv.ECDH(peerPub)
	if err != nil {
		return nil, ErrCriptografia
	}
	key, aad, err := deriveEnvelopeKey(shared, electionID, roundID, domain, ephPub[:])
	if err != nil {
		return nil, ErrCriptografia
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, ErrCriptografia
	}
	var nonce [chacha20poly1305.NonceSize]byte
	pt, err := aead.Open(nil, nonce[:], ct, aad)
	if err != nil {
		return nil, ErrCriptografia
	}
	return pt, nil
}
