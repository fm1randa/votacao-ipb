// Ponte C/JNI do motor BLE Mesh (internal/blebridge + internal/bleproto +
// internal/store) para o spike da Fase 2 no iOS (c-archive/.xcframework) e no
// Android (c-shared/JNI).
//
// Convenção: toda função que devolve *C.char aloca com C.CString (malloc).
// No iOS, o Swift libera via VotacaoBleFree; no Android, jni_android.c libera
// imediatamente após converter em jstring.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/base64"
	"unsafe"

	"votacao-ipb/internal/blebridge"
)

// main é exigido por -buildmode=c-archive e -buildmode=c-shared.
func main() {}

var session = blebridge.NewSession()

//export VotacaoBleStartBoard
func VotacaoBleStartBoard(dataDir *C.char) *C.char {
	return C.CString(session.StartBoard(C.GoString(dataDir)).JSON())
}

//export VotacaoBleStartVoter
func VotacaoBleStartVoter(pairingURI *C.char) *C.char {
	return C.CString(session.StartVoter(C.GoString(pairingURI)).JSON())
}

//export VotacaoBleConfirmPairing
func VotacaoBleConfirmPairing() *C.char {
	return C.CString(session.ConfirmPairing().JSON())
}

//export VotacaoBleStop
func VotacaoBleStop() *C.char {
	return C.CString(session.Stop().JSON())
}

//export VotacaoBlePeerConnected
func VotacaoBlePeerConnected(peerID *C.char, mtu C.int) *C.char {
	return C.CString(session.PeerConnected(C.GoString(peerID), int(mtu)).JSON())
}

//export VotacaoBlePeerUpdateMTU
func VotacaoBlePeerUpdateMTU(peerID *C.char, mtu C.int) *C.char {
	return C.CString(session.PeerUpdateMTU(C.GoString(peerID), int(mtu)).JSON())
}

//export VotacaoBlePeerDisconnected
func VotacaoBlePeerDisconnected(peerID *C.char) *C.char {
	return C.CString(session.PeerDisconnected(C.GoString(peerID)).JSON())
}

//export VotacaoBleOnFrameReceived
func VotacaoBleOnFrameReceived(peerID *C.char, frameBase64 *C.char) *C.char {
	raw, err := base64.StdEncoding.DecodeString(C.GoString(frameBase64))
	if err != nil {
		res := blebridge.ActionResult{
			OK:    false,
			Error: "frame base64 inválido: " + err.Error(),
			State: session.State(),
		}
		return C.CString(res.JSON())
	}
	return C.CString(session.OnFrameReceived(C.GoString(peerID), raw).JSON())
}

//export VotacaoBleCastVote
func VotacaoBleCastVote(token *C.char, kind C.int, voteeID C.uint) *C.char {
	return C.CString(session.CastVote(C.GoString(token), uint8(kind), uint32(voteeID)).JSON())
}

//export VotacaoBleTickRetransmit
func VotacaoBleTickRetransmit() *C.char {
	return C.CString(session.TickRetransmit().JSON())
}

//export VotacaoBleBoardCloseRound
func VotacaoBleBoardCloseRound() *C.char {
	return C.CString(session.BoardCloseRound().JSON())
}

//export VotacaoBleBoardOpenNextRound
func VotacaoBleBoardOpenNextRound() *C.char {
	return C.CString(session.BoardOpenNextRound().JSON())
}

//export VotacaoBleBoardIngestVoteQR
func VotacaoBleBoardIngestVoteQR(qr *C.char) *C.char {
	return C.CString(session.BoardIngestVoteQR(C.GoString(qr)).JSON())
}

//export VotacaoBleGetState
func VotacaoBleGetState() *C.char {
	return C.CString(session.State().JSON())
}

//export VotacaoBleVerifyVectors
func VotacaoBleVerifyVectors() *C.char {
	return C.CString(blebridge.VerifyVectorsJSON(nil).JSON())
}

//export VotacaoBleDispatch
func VotacaoBleDispatch(commandJSON *C.char) *C.char {
	return C.CString(session.Dispatch(C.GoString(commandJSON)).JSON())
}

//export VotacaoBleFree
func VotacaoBleFree(p *C.char) {
	if p != nil {
		C.free(unsafe.Pointer(p))
	}
}
