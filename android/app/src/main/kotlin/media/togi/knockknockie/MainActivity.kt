package media.togi.knockknockie

import android.content.Intent
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import media.togi.knockknockie.model.AppModel
import media.togi.knockknockie.push.PushIntents
import media.togi.knockknockie.ui.KnockieRoot
import media.togi.knockknockie.ui.KnockieTheme

/**
 * The only activity. A FragmentActivity because BiometricPrompt needs one. It opens on a `knockie://pair` link, on a
 * knock notification, and from the launcher.
 */
class MainActivity : FragmentActivity() {
    private val model: AppModel by viewModels {
        object : ViewModelProvider.Factory {
            @Suppress("UNCHECKED_CAST")
            override fun <T : ViewModel> create(modelClass: Class<T>): T = AppModel((application as KnockieApp).container) as T
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        // Taps that arrive while another app draws over this one are dropped: an overlay must not be able to press
        // "Let in" for the person (Android 9 to 11 lack the system's own protection for this).
        window.decorView.filterTouchesWhenObscured = true
        if (!BuildConfig.DEBUG) {
            // Host, code and address stay out of screenshots and the app switcher.
            window.setFlags(WindowManager.LayoutParams.FLAG_SECURE, WindowManager.LayoutParams.FLAG_SECURE)
        }
        model.setPresence(BiometricPresence(this))
        lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onStart(owner: LifecycleOwner) = model.onForeground()
            override fun onStop(owner: LifecycleOwner) = model.onBackground()
        })
        if (savedInstanceState == null) handle(intent)
        setContent {
            KnockieTheme { KnockieRoot(model) }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handle(intent)
    }

    override fun onDestroy() {
        // The prompt belongs to this activity: the view model must not keep it.
        model.setPresence(null)
        super.onDestroy()
    }

    private fun handle(intent: Intent) {
        val data = intent.dataString
        if (intent.action == Intent.ACTION_VIEW && data != null) {
            model.receiveLink(data)
            return
        }
        intent.getStringExtra(PushIntents.EXTRA_REQUEST_ID)?.let { requestId ->
            model.openKnock(intent.getStringExtra(PushIntents.EXTRA_SERVER_ID), requestId, intent.getStringExtra(PushIntents.EXTRA_FOCUS_TOKEN))
        }
    }
}
