package media.togi.knockknockie.push

import com.google.firebase.messaging.FirebaseMessaging
import kotlin.coroutines.resume
import kotlinx.coroutines.suspendCancellableCoroutine

/** This build has push: Firebase Cloud Messaging, configured by the builder's `google-services.json`. */
object PushPlatform {
    const val AVAILABLE = true

    /**
     * The FCM registration token of this install; null when Google Play services cannot give one. This is the classic
     * token API, which Firebase keeps working unless the manifest opts into its newer registration flow; it is the one
     * `PUT /v1/push` with provider `fcm` expects.
     */
    @Suppress("DEPRECATION")
    suspend fun token(): String? = suspendCancellableCoroutine { continuation ->
        FirebaseMessaging.getInstance().token.addOnCompleteListener { task ->
            continuation.resume(if (task.isSuccessful) task.result else null)
        }
    }
}
