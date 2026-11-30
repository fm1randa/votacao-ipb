package bleproto

import (
	"encoding/binary"
	"errors"
	"time"
)

// Constantes da camada de fragmentação GATT (§3.4).
const (
	FrameHeaderSize = 5
	ATTHeaderSize   = 3 // overhead padrão ATT Write/Notify no BLE

	MinMTU     = 23  // mínimo obrigatório BLE 4.x (20B por write/notify)
	DefaultMTU = 185 // típico iOS
	MaxMTU     = 517 // máximo negociável Android/iOS

	FrameFlagFirst uint8 = 0x01
	FrameFlagLast  uint8 = 0x02

	DefaultReassemblyTimeout = 5 * time.Second
	MaxConcurrentTransfers   = 8
)

var (
	ErrMTUInvalido          = errors.New("MTU inválido (mínimo 23 bytes)")
	ErrFrameInvalido        = errors.New("frame GATT inválido ou fora de ordem")
	ErrTransferenciaExpirada = errors.New("transferência GATT expirada")
)

// SplitFrames fragmenta um pacote serializado em frames GATT adequados ao MTU
// negociado no link (23..517 bytes). Cada frame tem 5 bytes de cabeçalho +
// até (mtu - 3 - 5) bytes de payload útil.
func SplitFrames(xferID uint16, packet []byte, mtu int) ([][]byte, error) {
	if mtu < MinMTU {
		return nil, ErrMTUInvalido
	}
	if mtu > MaxMTU {
		mtu = MaxMTU
	}
	if len(packet) == 0 {
		return nil, ErrPacoteInvalido
	}
	if len(packet) > MaxPacketSize {
		return nil, ErrPacoteGrandeDemais
	}
	maxPayload := mtu - ATTHeaderSize - FrameHeaderSize
	if maxPayload < 1 {
		return nil, ErrMTUInvalido
	}

	total := (len(packet) + maxPayload - 1) / maxPayload
	if total > 0xFFFF {
		return nil, ErrPacoteGrandeDemais
	}
	frames := make([][]byte, 0, total)
	for i := 0; i < total; i++ {
		start := i * maxPayload
		end := start + maxPayload
		if end > len(packet) {
			end = len(packet)
		}
		var flags uint8
		if i == 0 {
			flags |= FrameFlagFirst
		}
		if i == total-1 {
			flags |= FrameFlagLast
		}
		chunk := packet[start:end]
		frame := make([]byte, FrameHeaderSize+len(chunk))
		frame[0] = flags
		binary.BigEndian.PutUint16(frame[1:3], xferID)
		binary.BigEndian.PutUint16(frame[3:5], uint16(i))
		copy(frame[5:], chunk)
		frames = append(frames, frame)
	}
	return frames, nil
}

type partialTransfer struct {
	started  time.Time
	nextIdx  uint16
	buf      []byte
}

// Reassembler remonta pacotes fragmentados recebidos num único link GATT.
// Não é seguro para uso concorrente sem lock externo (uma instância por link).
type Reassembler struct {
	timeout time.Duration
	now     func() time.Time
	active  map[uint16]*partialTransfer
}

// NewReassembler cria um remontador de link GATT com timeout padrão de 5 s.
func NewReassembler() *Reassembler {
	return &Reassembler{
		timeout: DefaultReassemblyTimeout,
		now:     time.Now,
		active:  make(map[uint16]*partialTransfer),
	}
}

// Push alimenta um frame GATT recebido. Devolve (pacoteCompleto, true, nil)
// quando o último fragmento completa a transferência; (nil, false, nil) se
// ainda faltam fragmentos.
func (r *Reassembler) Push(frame []byte) ([]byte, bool, error) {
	now := r.now()
	r.evictExpired(now)

	if len(frame) < FrameHeaderSize {
		return nil, false, ErrFrameInvalido
	}
	flags := frame[0]
	xferID := binary.BigEndian.Uint16(frame[1:3])
	fragIdx := binary.BigEndian.Uint16(frame[3:5])
	payload := frame[FrameHeaderSize:]

	isFirst := flags&FrameFlagFirst != 0
	isLast := flags&FrameFlagLast != 0

	// Caso rápido: pacote inteiro num único frame (FIRST|LAST, fragIdx == 0).
	if isFirst && isLast {
		if fragIdx != 0 || len(payload) == 0 {
			return nil, false, ErrFrameInvalido
		}
		if len(payload) > MaxPacketSize {
			return nil, false, ErrPacoteGrandeDemais
		}
		delete(r.active, xferID)
		out := append([]byte(nil), payload...)
		return out, true, nil
	}

	if isFirst {
		if fragIdx != 0 || len(payload) == 0 {
			return nil, false, ErrFrameInvalido
		}
		if len(r.active) >= MaxConcurrentTransfers {
			if _, exists := r.active[xferID]; !exists {
				r.evictOldest()
			}
		}
		buf := make([]byte, len(payload))
		copy(buf, payload)
		r.active[xferID] = &partialTransfer{
			started: now,
			nextIdx: 1,
			buf:     buf,
		}
		return nil, false, nil
	}

	tr, ok := r.active[xferID]
	if !ok {
		return nil, false, ErrFrameInvalido
	}
	if fragIdx != tr.nextIdx {
		delete(r.active, xferID)
		return nil, false, ErrFrameInvalido
	}
	if len(tr.buf)+len(payload) > MaxPacketSize {
		delete(r.active, xferID)
		return nil, false, ErrPacoteGrandeDemais
	}
	tr.buf = append(tr.buf, payload...)
	tr.nextIdx++

	if isLast {
		out := tr.buf
		delete(r.active, xferID)
		return out, true, nil
	}
	return nil, false, nil
}

// ActiveCount devolve quantas transferências incompletas estão em memória.
func (r *Reassembler) ActiveCount() int {
	r.evictExpired(r.now())
	return len(r.active)
}

func (r *Reassembler) evictExpired(now time.Time) {
	for id, tr := range r.active {
		if now.Sub(tr.started) > r.timeout {
			delete(r.active, id)
		}
	}
}

func (r *Reassembler) evictOldest() {
	var oldestID uint16
	var oldestTime time.Time
	first := true
	for id, tr := range r.active {
		if first || tr.started.Before(oldestTime) {
			oldestID = id
			oldestTime = tr.started
			first = false
		}
	}
	if !first {
		delete(r.active, oldestID)
	}
}
