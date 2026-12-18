package media.togi.knockknockie.data

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import media.togi.knockknockie.model.AliasState
import media.togi.knockknockie.model.AppIcon
import media.togi.knockknockie.model.IconSelection

/** Reads and switches the launcher alias that is the app's icon. Only ever called for an explicit choice. */
object AppIcons {
    private fun component(context: Context, icon: AppIcon) = ComponentName(context.packageName, icon.aliasName)

    private fun states(context: Context): Map<AppIcon, AliasState> = AppIcon.entries.associateWith { icon ->
        when (context.packageManager.getComponentEnabledSetting(component(context, icon))) {
            PackageManager.COMPONENT_ENABLED_STATE_ENABLED -> AliasState.Enabled
            PackageManager.COMPONENT_ENABLED_STATE_DISABLED -> AliasState.Disabled
            else -> AliasState.Default
        }
    }

    fun current(context: Context): AppIcon = IconSelection.current(states(context))

    /** Makes [icon] the launcher icon. The launcher may refresh or restart for a moment; the app keeps running. */
    fun apply(context: Context, icon: AppIcon) {
        for ((alias, enabled) in IconSelection.changes(states(context), icon)) {
            context.packageManager.setComponentEnabledSetting(
                component(context, alias),
                if (enabled) PackageManager.COMPONENT_ENABLED_STATE_ENABLED else PackageManager.COMPONENT_ENABLED_STATE_DISABLED,
                PackageManager.DONT_KILL_APP,
            )
        }
    }
}
