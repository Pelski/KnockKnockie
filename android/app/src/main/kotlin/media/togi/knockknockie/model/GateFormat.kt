package media.togi.knockknockie.model

import java.security.MessageDigest
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import media.togi.knockknockie.api.GateEntry

/** How long a browser is let in. */
enum class LetInDuration(val seconds: Int) {
    Minutes15(900),
    Hour1(3600),
    Hours3(10_800),
    Hours8(28_800),
    Hours24(86_400),
    Days3(259_200),
    Days7(604_800),
    Days14(1_209_600),
    Days30(2_592_000),
}

/** The log of attempts for one calendar day. */
data class EntryDay(val day: LocalDate, val entries: List<GateEntry>)

object GateFormat {
    /** The entries grouped by calendar day, newest day first and newest entry first within it. */
    fun groupByDay(entries: List<GateEntry>, zone: ZoneId): List<EntryDay> =
        entries.groupBy { it.at.atZone(zone).toLocalDate() }
            .map { (day, items) -> EntryDay(day, items.sortedByDescending { it.at }) }
            .sortedByDescending { it.day }

    /** The flag emoji of a two-letter country code; null when there is no usable code. */
    fun flag(country: String?): String? {
        if (country == null || country.length != 2 || !country.all { it in 'A'..'Z' || it in 'a'..'z' }) return null
        return country.uppercase().map { Character.toChars(0x1F1E6 + (it - 'A')).concatToString() }.joinToString("")
    }

    /** "🇵🇱 198.51.100.7": the flag and the address that are known; null when neither is. */
    fun place(ip: String?, country: String?): String? =
        listOfNotNull(flag(country), ip?.takeIf { it.isNotEmpty() }).takeIf { it.isNotEmpty() }?.joinToString(" ")

    /** The key id in two groups: "51183a60 89435246". */
    fun fingerprint(keyId: String): String = if (keyId.length == 16) "${keyId.substring(0, 8)} ${keyId.substring(8)}" else keyId

    /** How much of a session or request is left, in the unit the screen speaks. */
    sealed interface Remaining {
        data object Ending : Remaining
        data class Minutes(val value: Int) : Remaining
        data class Hours(val value: Int) : Remaining
        data class Days(val value: Int) : Remaining
    }

    fun remaining(until: Instant, now: Instant): Remaining {
        val seconds = until.epochSecond - now.epochSecond
        return when {
            seconds < 60 -> Remaining.Ending
            seconds < 3600 -> Remaining.Minutes((seconds / 60).toInt())
            seconds < 86_400 -> Remaining.Hours((seconds / 3600).toInt())
            else -> Remaining.Days((seconds / 86_400).toInt())
        }
    }
}

/**
 * The dots that stand for the code, the same ones the gate's page draws: per digit a 3×3 square of small circles with
 * that many lit. Which ones are lit is fixed per request: a shuffle of the nine cells seeded by
 * SHA-256("<requestId>:<digit index>"), the first `digit` cells of the shuffle are lit.
 */
object CodeDots {
    /** For each character of [code], the indices (0..8, row-major) of the lit cells. A character that is no digit lights none. */
    fun cells(requestId: String, code: String): List<List<Int>> = code.mapIndexed { index, char ->
        val seed = MessageDigest.getInstance("SHA-256").digest("$requestId:$index".toByteArray(Charsets.UTF_8))
        val cells = IntArray(9) { it }
        for (k in 8 downTo 1) {
            val j = (seed[k].toInt() and 0xff) % (k + 1)
            val swap = cells[k]
            cells[k] = cells[j]
            cells[j] = swap
        }
        val lit = if (char in '0'..'9') char - '0' else 0
        cells.take(lit)
    }
}

/**
 * The application's *name* is a label the server chose; its *id* is what the phone signs. Wherever a choice is made the
 * id is shown too when it differs from both the name and the host, so a server cannot make one application look like
 * another by naming.
 */
object AppLabel {
    /** The id to show next to the name; null when it adds nothing (it equals the name or the host). */
    fun idToShow(appId: String, appName: String, host: String): String? = appId.takeIf { !it.equals(appName, ignoreCase = true) && !it.equals(host, ignoreCase = true) }

    /** "Grafana (grafana-prod)", or just "Grafana" when the id adds nothing. */
    fun text(appId: String, appName: String, host: String): String = idToShow(appId, appName, host)?.let { "$appName ($it)" } ?: appName
}
