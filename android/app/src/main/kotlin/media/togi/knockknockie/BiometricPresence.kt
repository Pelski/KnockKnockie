package media.togi.knockknockie

import android.os.Build
import androidx.biometric.BiometricManager
import androidx.biometric.BiometricManager.Authenticators.BIOMETRIC_STRONG
import androidx.biometric.BiometricManager.Authenticators.BIOMETRIC_WEAK
import androidx.biometric.BiometricManager.Authenticators.DEVICE_CREDENTIAL
import androidx.biometric.BiometricPrompt
import androidx.core.content.ContextCompat
import androidx.fragment.app.FragmentActivity
import kotlin.coroutines.resume
import kotlinx.coroutines.suspendCancellableCoroutine
import media.togi.knockknockie.api.ApprovalScope
import media.togi.knockknockie.model.AppLabel
import media.togi.knockknockie.model.Approval
import media.togi.knockknockie.model.Presence
import media.togi.knockknockie.model.PresenceResult

/**
 * "Is the person holding the phone?" before a browser is let in: a strong biometric or the device credential. Android 9
 * and 10 cannot combine a strong biometric with the credential, so there a weak one is accepted too.
 */
class BiometricPresence(private val activity: FragmentActivity) : Presence {
    private val authenticators: Int =
        if (Build.VERSION.SDK_INT >= 30) BIOMETRIC_STRONG or DEVICE_CREDENTIAL else BIOMETRIC_WEAK or DEVICE_CREDENTIAL

    override suspend fun confirm(what: Approval): PresenceResult {
        if (BiometricManager.from(activity).canAuthenticate(authenticators) != BiometricManager.BIOMETRIC_SUCCESS) return PresenceResult.Unavailable
        return suspendCancellableCoroutine { continuation ->
            val callback = object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
                    if (continuation.isActive) continuation.resume(PresenceResult.Confirmed)
                }

                override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
                    val unavailable = errorCode == BiometricPrompt.ERROR_NO_DEVICE_CREDENTIAL ||
                        errorCode == BiometricPrompt.ERROR_NO_BIOMETRICS ||
                        errorCode == BiometricPrompt.ERROR_HW_NOT_PRESENT ||
                        errorCode == BiometricPrompt.ERROR_HW_UNAVAILABLE
                    if (continuation.isActive) continuation.resume(if (unavailable) PresenceResult.Unavailable else PresenceResult.Cancelled)
                }
            }
            val prompt = BiometricPrompt(activity, ContextCompat.getMainExecutor(activity), callback)
            val info = BiometricPrompt.PromptInfo.Builder()
                .setTitle(activity.getString(R.string.presence_title, what.host))
                .setSubtitle(subtitle(what))
                .setDescription(scopeLine(what))
                .setAllowedAuthenticators(authenticators)
                .setConfirmationRequired(true) // a passive face match must not approve by itself
                .build()
            prompt.authenticate(info)
            continuation.invokeOnCancellation { prompt.cancelAuthentication() }
        }
    }

    /** The code and the address of the knock being approved, so a prompt for another knock looks different. */
    private fun subtitle(what: Approval): String {
        val code = activity.getString(R.string.presence_code, what.code)
        return if (what.ip.isEmpty()) code else "$code · ${what.ip}"
    }

    /** What the approval covers, so "everything" is never chosen unseen. The application is named with its id when that differs. */
    private fun scopeLine(what: Approval): String {
        val app = AppLabel.text(what.appId, what.appName, what.host)
        return if (what.scope == ApprovalScope.All) activity.getString(R.string.presence_scope_all, app)
        else activity.getString(R.string.presence_scope_app, app)
    }
}
