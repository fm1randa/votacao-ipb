// Camada JNI fina compilada apenas quando GOOS=android (sufixo _android.c).
// Exporta símbolos Java_app_votacao_ipb_BleEngine_* diretamente em
// libvotacao_ble.so delegando para os exports Go em main.go.

#include <jni.h>
#include <stdlib.h>
#include "_cgo_export.h"

static jstring to_jstring_and_free(JNIEnv *env, char *cstr) {
    if (cstr == NULL) {
        return (*env)->NewStringUTF(env, "");
    }
    jstring out = (*env)->NewStringUTF(env, cstr);
    VotacaoBleFree(cstr);
    return out;
}

static char *dup_jstring(JNIEnv *env, jstring jstr) {
    if (jstr == NULL) {
        return (char *)calloc(1, 1);
    }
    const char *utf = (*env)->GetStringUTFChars(env, jstr, NULL);
    if (utf == NULL) {
        return (char *)calloc(1, 1);
    }
    jsize len = (*env)->GetStringUTFLength(env, jstr);
    char *copy = (char *)malloc((size_t)len + 1);
    if (copy != NULL) {
        for (jsize i = 0; i < len; i++) {
            copy[i] = utf[i];
        }
        copy[len] = '\0';
    }
    (*env)->ReleaseStringUTFChars(env, jstr, utf);
    return copy;
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeStartBoard(JNIEnv *env, jclass clazz, jstring dataDir) {
    (void)clazz;
    char *dir = dup_jstring(env, dataDir);
    char *res = VotacaoBleStartBoard(dir);
    free(dir);
    return to_jstring_and_free(env, res);
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeStartVoter(JNIEnv *env, jclass clazz, jstring pairingURI) {
    (void)clazz;
    char *uri = dup_jstring(env, pairingURI);
    char *res = VotacaoBleStartVoter(uri);
    free(uri);
    return to_jstring_and_free(env, res);
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeConfirmPairing(JNIEnv *env, jclass clazz) {
    (void)clazz;
    return to_jstring_and_free(env, VotacaoBleConfirmPairing());
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeStop(JNIEnv *env, jclass clazz) {
    (void)clazz;
    return to_jstring_and_free(env, VotacaoBleStop());
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativePeerConnected(JNIEnv *env, jclass clazz, jstring peerID, jint mtu) {
    (void)clazz;
    char *pid = dup_jstring(env, peerID);
    char *res = VotacaoBlePeerConnected(pid, (int)mtu);
    free(pid);
    return to_jstring_and_free(env, res);
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativePeerUpdateMTU(JNIEnv *env, jclass clazz, jstring peerID, jint mtu) {
    (void)clazz;
    char *pid = dup_jstring(env, peerID);
    char *res = VotacaoBlePeerUpdateMTU(pid, (int)mtu);
    free(pid);
    return to_jstring_and_free(env, res);
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativePeerDisconnected(JNIEnv *env, jclass clazz, jstring peerID) {
    (void)clazz;
    char *pid = dup_jstring(env, peerID);
    char *res = VotacaoBlePeerDisconnected(pid);
    free(pid);
    return to_jstring_and_free(env, res);
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeOnFrameReceived(JNIEnv *env, jclass clazz, jstring peerID, jstring frameBase64) {
    (void)clazz;
    char *pid = dup_jstring(env, peerID);
    char *f64 = dup_jstring(env, frameBase64);
    char *res = VotacaoBleOnFrameReceived(pid, f64);
    free(pid);
    free(f64);
    return to_jstring_and_free(env, res);
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeCastVote(JNIEnv *env, jclass clazz, jstring token, jint kind, jint voteeID) {
    (void)clazz;
    char *tok = dup_jstring(env, token);
    char *res = VotacaoBleCastVote(tok, (int)kind, (unsigned int)voteeID);
    free(tok);
    return to_jstring_and_free(env, res);
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeTickRetransmit(JNIEnv *env, jclass clazz) {
    (void)clazz;
    return to_jstring_and_free(env, VotacaoBleTickRetransmit());
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeBoardCloseRound(JNIEnv *env, jclass clazz) {
    (void)clazz;
    return to_jstring_and_free(env, VotacaoBleBoardCloseRound());
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeBoardOpenNextRound(JNIEnv *env, jclass clazz) {
    (void)clazz;
    return to_jstring_and_free(env, VotacaoBleBoardOpenNextRound());
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeBoardIngestVoteQR(JNIEnv *env, jclass clazz, jstring qr) {
    (void)clazz;
    char *q = dup_jstring(env, qr);
    char *res = VotacaoBleBoardIngestVoteQR(q);
    free(q);
    return to_jstring_and_free(env, res);
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeGetState(JNIEnv *env, jclass clazz) {
    (void)clazz;
    return to_jstring_and_free(env, VotacaoBleGetState());
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeVerifyVectors(JNIEnv *env, jclass clazz) {
    (void)clazz;
    return to_jstring_and_free(env, VotacaoBleVerifyVectors());
}

JNIEXPORT jstring JNICALL
Java_app_votacao_ipb_BleEngine_nativeDispatch(JNIEnv *env, jclass clazz, jstring commandJSON) {
    (void)clazz;
    char *cmd = dup_jstring(env, commandJSON);
    char *res = VotacaoBleDispatch(cmd);
    free(cmd);
    return to_jstring_and_free(env, res);
}
