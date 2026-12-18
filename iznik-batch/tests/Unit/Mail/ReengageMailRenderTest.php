<?php

namespace Tests\Unit\Mail;

use App\Mail\Reengage\ReengageMail;
use App\Services\ReengageContentService;
use Tests\TestCase;

/**
 * Renders the first-week onboarding tip template. (Kept under the historical
 * "reengage" file/class names; the feature is onboarding.)
 */
class ReengageMailRenderTest extends TestCase
{
    private function data(int $day): array
    {
        return (new ReengageContentService())->previewContent($day, 'alex@example.com');
    }

    // ── Blade/MJML source rendering (cheap; no MJML compile) ─────────────────

    public function test_day1_sets_expectation_and_shows_good_offer_tip(): void
    {
        $html = view('emails.mjml.reengage.tip', $this->data(1))->render();

        $this->assertStringContainsString('Welcome to Freegle', $html);
        $this->assertStringContainsString('one short tip a day', $html);   // expectation-setting
        $this->assertStringContainsString('Day 1 of 5', $html);            // progress
        $this->assertStringContainsString('What makes a good offer', $html);
        $this->assertStringContainsString('Offer something', $html);       // CTA
        $this->assertStringContainsString('alex@example.com', $html);      // footer recipient

        // We don't tell people to state where they are: postcode-based posting
        // fills in the area automatically, and personal details belong in chat,
        // not a public post.
        $this->assertStringNotContainsString('Roughly where you are', $html);
        $this->assertStringNotContainsString('so people know if they can collect', $html);
    }

    public function test_day2_challenges_the_nobody_wants_it_instinct(): void
    {
        $html = view('emails.mjml.reengage.tip', $this->data(2))->render();

        $this->assertStringContainsString('nobody', $html);
        $this->assertStringContainsString('cupboard', $html);
        $this->assertStringContainsString('Offer something', $html);
    }

    public function test_day3_encourages_a_wanted_post(): void
    {
        $html = view('emails.mjml.reengage.tip', $this->data(3))->render();

        $this->assertStringContainsString('Post a wanted', $html);
        $this->assertStringContainsString('/ask', $html);   // wanted CTA target

        // Same as the offer tip: no "state your location" advice - the area comes
        // from the poster's postcode.
        $this->assertStringNotContainsString('Roughly where you are', $html);
    }

    public function test_day4_promotes_search(): void
    {
        $html = view('emails.mjml.reengage.tip', $this->data(4))->render();

        $this->assertStringContainsString('search', $html);
        $this->assertStringContainsString('Search Freegle', $html);
    }

    public function test_day1_gives_safe_neighbourly_collection_guidance(): void
    {
        // The safety/etiquette message that hundreds of groups put in their own
        // welcome mails - arrange privately in chat (not a public post), keep to a
        // doorstep handover, use common sense - lands on day 1: a new member can be
        // arranging their first pickup within the hour of their first offer, so it
        // must not wait until the day-5 wrap-up.
        $html = view('emails.mjml.reengage.tip', $this->data(1))->render();

        $this->assertStringContainsString('doorstep handover', $html);
        $this->assertStringContainsString('in Freegle chat rather than in a public post', $html);
        $this->assertStringContainsString('common sense', $html);
    }

    public function test_every_tip_is_signed_by_the_team_and_names_the_local_volunteers(): void
    {
        // The tips are written centrally, so they must not read as if a local
        // volunteer wrote them. They are signed by the Freegle team and say who the
        // local volunteers are, as the admin and birthday mails do.
        for ($day = 1; $day <= ReengageContentService::TIPS; $day++) {
            $html = view('emails.mjml.reengage.tip', $this->data($day))->render();
            $text = view('emails.text.reengage.tip', $this->data($day))->render();

            foreach (['html' => $html, 'text' => $text] as $kind => $out) {
                $this->assertStringContainsString('The Freegle team', $out, "day {$day} {$kind} sign-off");
                $this->assertStringContainsString('Your local volunteers at Edinburgh Freegle are Priya and Sam.', $out, "day {$day} {$kind} volunteers");
                $this->assertStringNotContainsString('Your local Freegle volunteer', $out, "day {$day} {$kind} must not sign as a volunteer");
            }
        }
    }

    public function test_signoff_names_no_volunteers_when_there_are_none(): void
    {
        $data = array_merge($this->data(1), ['volunteerLine' => null]);

        foreach (['emails.mjml.reengage.tip', 'emails.text.reengage.tip'] as $view) {
            $out = view($view, $data)->render();

            $this->assertStringContainsString('The Freegle team', $out);
            $this->assertStringNotContainsString('Your local volunteer', $out);
        }
    }

    public function test_volunteer_line_wording(): void
    {
        $this->assertNull(ReengageContentService::volunteerLine([]));
        $this->assertSame('Your local volunteer is Ann.', ReengageContentService::volunteerLine(['Ann']));
        $this->assertSame('Your local volunteers are Ann and Bob.', ReengageContentService::volunteerLine(['Ann', 'Bob']));
        $this->assertSame('Your local volunteers are Ann, Bob and Cat.', ReengageContentService::volunteerLine(['Ann', 'Bob', 'Cat']));

        // With the community, which the tip carries because nothing else in it
        // says where the names are from.
        $this->assertSame(
            'Your local volunteer at Bristol Freegle is Ann.',
            ReengageContentService::volunteerLine(['Ann'], 'Bristol Freegle')
        );
        $this->assertSame(
            'Your local volunteers at Bristol Freegle are Ann and Bob.',
            ReengageContentService::volunteerLine(['Ann', 'Bob'], 'Bristol Freegle')
        );
        $this->assertSame('Your local volunteer is Ann.', ReengageContentService::volunteerLine(['Ann'], '  '));
        $this->assertNull(ReengageContentService::volunteerLine(['', '  '], 'Bristol Freegle'));

        // A big team is cut to the first seven, and then the line must not claim
        // to be the whole list.
        $nine = ['A1', 'A2', 'A3', 'A4', 'A5', 'A6', 'A7', 'A8', 'A9'];
        $this->assertSame(
            'Your local volunteers include A1, A2, A3, A4, A5, A6 and A7.',
            ReengageContentService::volunteerLine($nine)
        );
    }

    public function test_volunteer_names_are_escaped_in_the_html(): void
    {
        $data = array_merge($this->data(1), [
            'volunteerLine' => ReengageContentService::volunteerLine(['<b>Ann</b>', 'Bob']),
        ]);

        $html = view('emails.mjml.reengage.tip', $data)->render();

        $this->assertStringContainsString('&lt;b&gt;Ann&lt;/b&gt;', $html);
        $this->assertStringNotContainsString('<b>Ann</b>', $html);
    }

    public function test_template_escapes_user_supplied_content(): void
    {
        $data = array_merge($this->data(1), ['name' => '<script>alert(1)</script>']);

        $html = view('emails.mjml.reengage.tip', $data)->render();

        $this->assertStringContainsString('&lt;script&gt;', $html);
        $this->assertStringNotContainsString('<script>alert(1)</script>', $html);
    }

    // ── Full MJML compile + Mailable wiring ──────────────────────────────────

    public function test_tip_mailable_compiles_to_html(): void
    {
        $mail = new ReengageMail('Alex', 'alex@example.com', 'Subject', 'tip', 0, $this->data(1));

        $html = $mail->render();

        $this->assertStringContainsString('Offer something', $html);
        $this->assertStringContainsString('The Freegle team', $html);
        $this->assertStringContainsString('Your local volunteers at Edinburgh Freegle are Priya and Sam.', $html);
        $this->assertStringContainsString('<html', strtolower($html)); // compiled, not raw MJML
        $this->assertStringNotContainsString('<mjml>', strtolower($html));
    }

    public function test_email_type_is_reengage(): void
    {
        $mail = new ReengageMail('Alex', 'alex@example.com', 'Subject', 'tip', 5, $this->data(1));

        $this->assertSame('Reengage', $mail->getEmailType());
    }

    public function test_plain_text_alternative_renders(): void
    {
        $text = view('emails.text.reengage.tip', $this->data(1))->render();

        $this->assertStringContainsString('Welcome to Freegle', $text);
        $this->assertStringContainsString('Offer something', $text);
        $this->assertStringContainsString('The Freegle team', $text);
        $this->assertStringNotContainsString('<mj-', $text);
    }

    // ── Link tracking (effectiveness measurement) ────────────────────────────

    /**
     * A real send (userId > 0) must route EVERY clickable link the template
     * renders through a tracked redirect (/e/d/r/...), so the onboarding funnel's
     * click-through is measurable: the per-day primary button plus the footer
     * settings and unsubscribe links. (Opens are covered separately by the pixel.)
     */
    public function test_real_send_tracks_every_rendered_link(): void
    {
        $mail = new ReengageMail('Alex', 'alex@example.com', 'Subject', 'tip', 987654321, $this->data(1));

        $html = $mail->render();

        // Tracked-redirect wrapper present at all.
        $this->assertStringContainsString('/e/d/r/', $html);
        // Primary CTA button, with the give/find/browse distinction preserved in
        // the click action (day 1's CTA is /give).
        $this->assertStringContainsString('p=primary_cta', $html);
        $this->assertStringContainsString('a=give', $html);
        // Footer links.
        $this->assertStringContainsString('p=footer_settings', $html);
        $this->assertStringContainsString('p=footer_unsubscribe', $html);
    }

    /**
     * The tracked CTA follows the day's destination: day 3 points at /ask.
     */
    public function test_cta_action_matches_the_day_destination(): void
    {
        $mail = new ReengageMail('Alex', 'alex@example.com', 'Subject', 'tip', 987654321, $this->data(3));

        $html = $mail->render();

        $this->assertStringContainsString('p=primary_cta', $html);
        $this->assertStringContainsString('a=find', $html);
    }

    /**
     * Previews (userId 0) stay deliberately untracked so sample renders never
     * pollute the effectiveness stats: links remain raw.
     */
    public function test_preview_leaves_links_untracked(): void
    {
        $mail = new ReengageMail('Alex', 'alex@example.com', 'Subject', 'tip', 0, $this->data(1));

        $html = $mail->render();

        $this->assertStringNotContainsString('/e/d/r/', $html);
        $this->assertStringContainsString('/give', $html);   // raw CTA destination
    }

    /**
     * Tracking the VISIBLE unsubscribe link must not disturb the keyed one-click
     * URL that addListUnsubscribeHeaders() reads from $this->content for the RFC
     * 8058 List-Unsubscribe header: build() must wrap only its local copy. A
     * tracked redirect in that header would break no-session one-click
     * unsubscribe from Gmail/Yahoo.
     */
    public function test_real_send_keeps_keyed_unsubscribe_url_for_header(): void
    {
        $data = $this->data(1);
        $mail = new ReengageMail('Alex', 'alex@example.com', 'Subject', 'tip', 987654321, $data);

        $mail->render();

        // The property the List-Unsubscribe header is built from is untouched.
        $this->assertSame($data['unsubscribeUrl'], $mail->content['unsubscribeUrl']);
        $this->assertStringNotContainsString('/e/d/r/', $mail->content['unsubscribeUrl']);
    }

    /**
     * The reworked day-1 condition tip drops the awkward "honest is perfect"
     * phrasing for the clearer "even broken things can find a home" wording.
     */
    public function test_day1_condition_tip_uses_reworded_copy(): void
    {
        $html = view('emails.mjml.reengage.tip', $this->data(1))->render();

        $this->assertStringContainsString('even broken things can find a home', $html);
        $this->assertStringNotContainsString('honest is perfect', $html);
    }
}
