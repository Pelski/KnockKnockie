package media.togi.knockknockie.push

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import media.togi.knockknockie.KnockieApp
import media.togi.knockknockie.MainActivity
import media.togi.knockknockie.R
import media.togi.knockknockie.data.PairedServer
import media.togi.knockknockie.model.GateFailure
import media.togi.knockknockie.model.AppLabel
import media.togi.knockknockie.model.KnockPayload
import media.togi.knockknockie.model.KnockText
import media.togi.knockknockie.ui.messageRes

/** The notifications about knocks: the channel, the notification with its two actions, and what comes after an action. */
object Notifications {
    /** The channel of knocks. Its id is part of the push contract (the server names it too). */
    const val CHANNEL_KNOCK = "knock"
    private const val CHANNEL_SENDING = "sending"

    private const val ID = 1
    private const val EXTRA_SERVER = "kk.serverId"
    private const val EXTRA_REQUEST = "kk.requestId"

    fun createChannels(context: Context) {
        val manager = context.getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(
            NotificationChannel(CHANNEL_KNOCK, context.getString(R.string.channel_knock), NotificationManager.IMPORTANCE_HIGH).apply {
                description = context.getString(R.string.channel_knock_description)
            },
        )
        manager.createNotificationChannel(
            NotificationChannel(CHANNEL_SENDING, context.getString(R.string.channel_sending), NotificationManager.IMPORTANCE_LOW),
        )
    }

    fun canPost(context: Context): Boolean =
        Build.VERSION.SDK_INT < 33 || ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

    /** A new knock with "Let in" (an hour) and "Refuse". [server] is the server it most likely came from. */
    fun showKnock(context: Context, payload: KnockPayload, server: PairedServer?) {
        if (!canPost(context)) return
        // Host, code and address are what the owner signs; they are written from the signed fields whatever the
        // operator's template says, and the template's own text follows.
        val title = if (payload.canDecide) context.getString(R.string.notification_title, payload.host.orEmpty()) else payload.title ?: context.getString(R.string.notification_title, payload.host.orEmpty())
        val text = KnockText.body(payload.code?.let { context.getString(R.string.notification_code, it) }, payload.ip, payload.body, appName = payload.appName?.takeIf { it != payload.host }?.let { name -> AppLabel.text(payload.appId.orEmpty(), name, payload.host.orEmpty()) })
        val builder = base(context, CHANNEL_KNOCK, payload, server)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_MESSAGE)
            .setOnlyAlertOnce(true)
        if (payload.canDecide) {
            // The buttons are only offered with what a decision is signed over.
            builder.addAction(approveAction(context, payload))
            builder.addAction(denyAction(context, payload))
        }
        payload.expiresAt?.let { expires ->
            val left = expires.toEpochMilli() - System.currentTimeMillis()
            if (left > 0) builder.setTimeoutAfter(left)
        }
        notify(context, payload.requestId, builder.build())
    }

    /** "Refuse": a broadcast, signed and posted in the background. It can never let anyone in. */
    private fun denyAction(context: Context, payload: KnockPayload): NotificationCompat.Action {
        val intent = PushIntents.put(Intent(PushIntents.ACTION_DENY).setClass(context, DecisionReceiver::class.java), PushIntents.dataOf(payload))
        val pending = PendingIntent.getBroadcast(
            context,
            (payload.requestId + PushIntents.ACTION_DENY).hashCode(),
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        return NotificationCompat.Action.Builder(null, context.getString(R.string.action_refuse), pending).build()
    }

    /**
     * "Let in" opens [ApproveActivity], which asks for the biometric or credential before anything is signed. It is an
     * activity, not a broadcast: another app that can fire a notification's actions (a notification listener, an
     * accessibility service) could otherwise approve a knock without the person ever being asked.
     */
    private fun approveAction(context: Context, payload: KnockPayload): NotificationCompat.Action {
        val intent = PushIntents.put(Intent(context, ApproveActivity::class.java), PushIntents.dataOf(payload))
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_NO_ANIMATION)
        val pending = PendingIntent.getActivity(
            context,
            (payload.requestId + PushIntents.ACTION_APPROVE).hashCode(),
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        // On Android 12 and newer the system also asks to unlock the device before the activity starts.
        return NotificationCompat.Action.Builder(null, context.getString(R.string.action_let_in), pending)
            .setAuthenticationRequired(true)
            .build()
    }

    /** The action was taken and the decision is on its way (it may wait for the network). */
    fun showSending(context: Context, payload: KnockPayload, approve: Boolean, server: PairedServer?) {
        if (!canPost(context)) return
        val builder = base(context, CHANNEL_KNOCK, payload, server)
            .setContentTitle(payload.host ?: context.getString(R.string.app_name))
            .setContentText(context.getString(if (approve) R.string.notification_letting_in else R.string.notification_refusing))
            .setOnlyAlertOnce(true)
            .setSilent(true)
            .setTimeoutAfter(SENDING_TIMEOUT_MS)
        notify(context, payload.requestId, builder.build())
    }

    /** What an action could not do. A tap leads to the knock in the app. */
    fun showFailure(context: Context, payload: KnockPayload, approve: Boolean, failure: GateFailure, server: PairedServer?) {
        if (!canPost(context)) return
        val reason = context.getString(failure.messageRes)
        val title = context.getString(if (approve) R.string.notification_not_let_in else R.string.notification_not_refused)
        val builder = base(context, CHANNEL_KNOCK, payload, server)
            .setContentTitle(title)
            .setContentText(listOfNotNull(payload.host, reason).joinToString(": "))
            .setAutoCancel(true)
        notify(context, payload.requestId, builder.build())
    }

    fun cancel(context: Context, requestId: String) {
        context.getSystemService(NotificationManager::class.java).cancel(requestId, ID)
    }

    /** Removes the delivered knock notifications of [serverId] whose request is not among [keep]. */
    fun clear(context: Context, serverId: String, keep: Set<String>) {
        val manager = context.getSystemService(NotificationManager::class.java)
        for (active in manager.activeNotifications) {
            if (active.id != ID) continue
            val extras = active.notification.extras
            if (extras.getString(EXTRA_SERVER) != serverId) continue
            val request = extras.getString(EXTRA_REQUEST) ?: continue
            if (request !in keep) manager.cancel(active.tag, active.id)
        }
    }

    /** The foreground notification of an expedited decision that WorkManager runs as a foreground service (Android 11 and older). */
    fun sendingForeground(context: Context): Notification =
        NotificationCompat.Builder(context, CHANNEL_SENDING)
            .setSmallIcon(R.drawable.ic_stat_knock)
            .setColor(ContextCompat.getColor(context, R.color.notification_accent))
            .setContentTitle(context.getString(R.string.notification_sending))
            .setOngoing(true)
            .setSilent(true)
            .build()

    private fun base(context: Context, channel: String, payload: KnockPayload, server: PairedServer?): NotificationCompat.Builder {
        val open = Intent(context, MainActivity::class.java)
            .setAction(Intent.ACTION_MAIN)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP)
            .putExtra(PushIntents.EXTRA_REQUEST_ID, payload.requestId)
            .putExtra(PushIntents.EXTRA_FOCUS_TOKEN, (context.applicationContext as KnockieApp).container.store.focusToken())
        server?.let { open.putExtra(PushIntents.EXTRA_SERVER_ID, it.id) }
        val tap = PendingIntent.getActivity(
            context,
            payload.requestId.hashCode(),
            open,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val extras = Bundle().apply {
            putString(EXTRA_REQUEST, payload.requestId)
            server?.let { putString(EXTRA_SERVER, it.id) }
        }
        return NotificationCompat.Builder(context, channel)
            .setSmallIcon(R.drawable.ic_stat_knock)
            .setColor(ContextCompat.getColor(context, R.color.notification_accent))
            .setContentIntent(tap)
            .setAutoCancel(true)
            .addExtras(extras)
    }

    private fun notify(context: Context, requestId: String, notification: Notification) {
        context.getSystemService(NotificationManager::class.java).notify(requestId, ID, notification)
    }

    private const val SENDING_TIMEOUT_MS = 10 * 60 * 1000L
}
