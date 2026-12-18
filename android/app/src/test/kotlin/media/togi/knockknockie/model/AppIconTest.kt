package media.togi.knockknockie.model

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AppIconTest {
    private val untouched = emptyMap<AppIcon, AliasState>()

    private fun only(icon: AppIcon) = AppIcon.entries.associateWith { if (it == icon) AliasState.Enabled else AliasState.Disabled }

    @Test
    fun anAppThatWasNeverTouchedUsesTheAutomaticIconAndNeedsNoSwitch() {
        assertEquals(AppIcon.Automatic, IconSelection.current(untouched))
        assertTrue(IconSelection.changes(untouched, AppIcon.Automatic).isEmpty())
    }

    @Test
    fun choosingAnIconEnablesItBeforeTheOldOneIsDisabledSoTheLauncherNeverHasNone() {
        assertEquals(listOf(AppIcon.Blue to true, AppIcon.Automatic to false), IconSelection.changes(untouched, AppIcon.Blue))
        assertEquals(listOf(AppIcon.Dark to true, AppIcon.Blue to false), IconSelection.changes(only(AppIcon.Blue), AppIcon.Dark))
        assertEquals(listOf(AppIcon.Automatic to true, AppIcon.Orange to false), IconSelection.changes(only(AppIcon.Orange), AppIcon.Automatic))
    }

    @Test
    fun theChosenIconIsTheOneThatIsOnAndChoosingItAgainChangesNothing() {
        for (icon in AppIcon.entries) {
            assertEquals(icon, IconSelection.current(only(icon)))
            assertTrue(IconSelection.changes(only(icon), icon).isEmpty())
        }
    }

    @Test
    fun anInterruptedSwitchThatLeftTwoOnKeepsTheExplicitChoiceAndTurnsTheOtherOff() {
        val both = mapOf(AppIcon.Light to AliasState.Enabled) // Automatic is still on by the manifest's default
        assertEquals(AppIcon.Light, IconSelection.current(both))
        assertEquals(listOf(AppIcon.Automatic to false), IconSelection.changes(both, AppIcon.Light))
    }

    @Test
    fun anInterruptedSwitchThatLeftNoneOnFallsBackToAutomaticAndRepairsIt() {
        val none = AppIcon.entries.associateWith { AliasState.Disabled }
        assertEquals(AppIcon.Automatic, IconSelection.current(none))
        assertEquals(listOf(AppIcon.Automatic to true), IconSelection.changes(none, AppIcon.Automatic))
    }

    @Test
    fun theManifestHasOneLauncherAliasPerIconAndOnlyAutomaticStartsEnabled() {
        val manifest = File("src/main/AndroidManifest.xml").readText()
        val aliases = Regex("""<activity-alias(.*?)</activity-alias>""", RegexOption.DOT_MATCHES_ALL).findAll(manifest).map { it.groupValues[1] }.toList()
        assertEquals(AppIcon.entries.size, aliases.size)
        for (icon in AppIcon.entries) {
            val alias = aliases.single { """android:name=".icon.${icon.name}"""" in it }
            assertTrue("android.intent.category.LAUNCHER" in alias)
            assertEquals(icon == AppIcon.Automatic, """android:enabled="true"""" in alias)
            assertEquals("media.togi.knockknockie.icon.${icon.name}", icon.aliasName)
        }
        // the activity itself is not a launcher entry any more: the aliases are
        val activity = manifest.substringBefore("<activity-alias").substringAfter("""android:name=".MainActivity"""")
        assertFalse("android.intent.category.LAUNCHER" in activity)
    }
}
