<?php

namespace App\Services\Ux;

use Carbon\Carbon;

/**
 * The words of the weekly UX mail (ux:weekly-report). The command works out what changed; this says it.
 *
 * The mail is read on a phone by people who do not know how the figures are made, so:
 *
 * - The first lines say how many things got worse and how many got better.
 * - What got worse comes first, and the biggest change first in that. Each change is one plain sentence with
 *   this week's share and the week before's, and names the page and the part of it as a member would.
 * - The same part of the site changing the same way on several pages is one change, not several.
 * - A device that did not change is not mentioned, and nor is a statistic, a code name or an HTML tag.
 * - Shares and relative changes only, never counts: how many people came depends on the weather and the news.
 */
final class WeeklyReportText
{
    /** At most this many lines about arrivals that moved by themselves; the rest are only mentioned. */
    private const TRAFFIC_LINES = 5;

    /** Arrivals that moved by this factor either way are worth a line under the change. */
    private const MOVED = 1.5;

    /** What was clicked is named only when it had at least this share of the trouble. */
    private const NAMED_SHARE = 0.25;

    /** Trouble that still happens to at least this share of the people, though it got better, is said to. */
    private const MOST = 0.5;

    /** The same titles as FLOW_TITLES in iznik-nuxt3/modtools/composables/useUxFlows.js. */
    public const FLOW_TITLES = [
        'give' => 'Offering something', 'ask' => 'Asking for something', 'reply' => 'Replying to a post',
        'chat_promise' => 'Promising an item', 'chat_outcome' => 'Marking taken or received',
        'login' => 'Signing in or joining', 'settings' => 'Settings',
    ];

    /** Steps whose name is not a page. A step that is a page takes its name from PAGE_TITLES. */
    private const STEP_TITLES = [
        'login/signup' => 'Signing up to Freegle', 'login/signin' => 'Logging in', 'login/forgot' => 'Forgotten password',
        'chat_promise/choose' => 'Promising an item: choosing who gets it',
        'chat_outcome/choose' => 'Saying what happened to a post',
        'settings/settings' => 'Settings: saving a change',
        'reply/COMPOSING' => 'Replying to a post: writing the reply',
        'reply/VALIDATING' => 'Replying to a post: the check on what was typed',
        'reply/AUTHENTICATING' => 'Replying to a post: logging in or signing up',
        'reply/JOINING_GROUP' => 'Replying to a post: joining the community',
        'reply/CREATING_CHAT' => 'Replying to a post: starting the chat',
        'reply/SHOWING_WELCOME' => 'Replying to a post: the welcome for new members',
        'reply/COMPLETED' => 'Replying to a post: after it is sent',
    ];

    /** Pages, by route name, as a member would say them. Any other page prints as its address. */
    private const PAGE_TITLES = [
        'index' => 'Home page', 'browse' => 'Browse', 'browse-term' => 'Browse', 'message-id' => 'The page for one post',
        'myposts' => 'My Posts', 'mypost-id-action' => 'My Posts, from a link in an email', 'chats' => 'Chats',
        'chats-id' => 'Chats', 'chitchat' => 'ChitChat', 'chitchat-id' => 'A thread in ChitChat',
        'settings' => 'Settings', 'help' => 'Help', 'post' => 'Making a post',
        'give' => 'Offering something: the first page', 'give-mobile' => 'Offering something: the first page',
        'give-mobile-photos' => 'Offering something: adding photos',
        'give-mobile-details' => 'Offering something: describing the item',
        'give-mobile-options' => 'Offering something: the options page', 'give-options' => 'Offering something: the options page',
        'give-whereami' => 'Offering something: saying where you are',
        'give-mobile-whereami' => 'Offering something: saying where you are',
        'give-whoami' => 'Offering something: giving your email address',
        'ask' => 'Asking for something: the first page', 'ask-mobile' => 'Asking for something: the first page',
        'find' => 'Asking for something: the first page',
        'ask-mobile-photos' => 'Asking for something: adding photos',
        'ask-mobile-details' => 'Asking for something: describing the item',
        'ask-whereami' => 'Asking for something: saying where you are',
        'ask-mobile-whereami' => 'Asking for something: saying where you are',
        'ask-whoami' => 'Asking for something: giving your email address',
        'explore' => 'Explore', 'explore-id' => "A community's page in Explore", 'explore-groupid-msgid' => 'A post opened from Explore',
        'explore-join-id' => 'Joining a community', 'explore-region-region' => "A region's page in Explore",
        'explore-place-place' => "A place's page in Explore", 'unsubscribe-id' => 'The Unsubscribe page', 'adsoff' => 'Turning off ads',
        'donate' => 'Donate', 'jobs' => 'Jobs', 'job-id' => 'A job advert', 'profile-id' => "A member's profile",
        'communityevent-id' => 'A community event', 'communityevents-groupid' => 'Community events',
        'volunteering-id' => 'A volunteering opportunity', 'volunteerings-groupid' => 'Volunteering',
        'forgot' => 'Forgotten password', 'stories-groupid' => 'Stories',
        'messages-pending-id-term' => 'ModTools: pending posts', 'messages-approved-id-term' => 'ModTools: approved posts',
        'members-approved-id-term' => 'ModTools: approved members', 'members-feedback' => 'ModTools: member feedback',
        'chats-review' => 'ModTools: chat review',
    ];

    /** Parts of a page, by component name. Any other component prints as its name in words. */
    private const PART_TITLES = [
        'AccountSection' => 'Account Settings', 'AutoComplete' => 'the box for a postcode or town',
        'ChatButton' => 'the button that opens a chat', 'ChatFooter' => 'the box for typing a message',
        'ChatListEntry' => 'a chat in the list', 'ChatMessage' => 'a message', 'ChatMessageAddress' => 'an address somebody sent',
        'ChatMessageCard' => 'the post a chat is about', 'ChatMessageImage' => 'a photo somebody sent',
        'ChatMessageInterested' => 'the first reply to a post', 'ChatMessagePromised' => 'the message that an item is promised',
        'ChatMessageText' => 'the words of a message', 'ChatMobileNavbar' => 'the bar at the top of a chat',
        'ChatNotice' => 'a notice', 'ChatReplyPane' => 'the reply box', 'DaDisableCTA' => 'the "Hate ads?" line',
        'EmailSettingsSection' => 'Email Settings', 'EmailValidator' => 'the email address box',
        'ExploreGroup' => 'a community', 'ExploreNearby' => 'communities near you', 'ExternalLink' => 'a link to another site',
        'GroupSelect' => 'choosing a community', 'JoinWithConfirm' => 'the Join button', 'MapGroup' => 'a community on the map',
        'MessageExpanded' => 'an open post', 'MessageInterested' => 'the "I\'m interested" button',
        'MessageList' => 'the list of posts', 'MessageListCounts' => 'the line that says how many posts are new',
        'MessageSummary' => 'a post in the list', 'MessageTextBody' => 'the words of a post', 'MyMessage' => 'one of your own posts',
        'MyMessageReply' => 'a reply to your post', 'MyPostsDonationAsk' => 'the request to donate',
        'MyPostsPostsList' => 'the list of your posts', 'NavbarDesktop' => 'the menu', 'NavbarMobile' => 'the menu',
        'NewUserInfo' => 'the welcome for new members', 'NoticeMessage' => 'a notice',
        'NumberIncrementDecrement' => 'the box for how many', 'OurMessage' => 'a post', 'OurToggle' => 'an on or off switch',
        'OutcomeBy' => 'choosing who took the item', 'PhotoCard' => 'a photo', 'PhotoUploader' => 'the photo box',
        'PinchMe' => 'zooming in on a photo', 'PostCard' => 'a post card', 'PostCode' => 'the postcode box',
        'PostFilters' => 'the filters', 'PostItem' => 'the "What is it?" box', 'PostMap' => 'the map',
        'PostMapAndList' => 'the map and the list of posts', 'PostMessageTablet' => 'the form', 'ProfileImage' => "a member's picture",
        'ProfileInfo' => "a member's profile pop-up", 'ProfileSection' => 'your profile', 'ReadMore' => 'the "Read more" link',
        'SettingsGroup' => 'the settings for one community', 'SidebarLeft' => 'the column on the left',
        'SidebarRight' => 'the column on the right', 'StripeDonate' => 'the donate buttons',
        'UserRatings' => "a member's thumbs up and down",
    ];

    /** Components that hold the rest of the page and so say nothing about where the click was. */
    private const WHOLE_PAGE = ['', 'LayoutCommon', 'VisibleWhen', 'app', 'default', 'index', 'post'];

    /** A device as the start of a line, after a preposition, and in a list. They are listed in this order. */
    private const DEVICES = [
        'desktop' => ['Computers', 'on computers', 'computers'],
        'mobile' => ['Website on phones', 'on the website on phones', 'website on phones'],
        'tablet' => ['Tablets', 'on tablets', 'tablets'],
        'app-ios' => ['iPhone app', 'in the iPhone app', 'iPhone app'],
        'app-android' => ['Android app', 'in the Android app', 'Android app'],
    ];

    /** A regret signal as a title, what it is a share of, and what happened to them. */
    private const REGRET_TITLES = [
        'withdrawn_24h' => ['Posts withdrawn within a day', 'posts', 'were withdrawn within a day'],
        'duplicate_10m' => ['The same post made twice', 'posts', 'were made again within ten minutes'],
        'promise_reneged' => ['Promises taken back', 'promises', 'were taken back'],
        'reply_after_taken' => ['Replies to a post that had already gone', 'replies', 'were to a post that had already gone'],
    ];

    /** What each rollup table's changes are called when the table cannot be compared. */
    private const TABLES = [
        'ux_flow_daily' => 'getting through each step', 'ux_component_daily' => 'clicks where nothing happened',
        'ux_regret_daily' => 'posts withdrawn and promises taken back',
    ];

    private const NUMBERS = ['no', 'one', 'two', 'three', 'four', 'five'];

    /** A funnel step: "Offering something: describing the item". */
    public static function stepTitle(string $flow, string $step): string
    {
        return self::STEP_TITLES[$flow.'/'.$step]
            ?? self::PAGE_TITLES[$step]
            ?? (self::FLOW_TITLES[$flow] ?? $flow).': the "'.$step.'" step';
    }

    /** A part of a page: "Browse: the filters", or just "Browse" when the component says nothing about where. */
    public static function partTitle(string $page, string $component): string
    {
        $part = self::part($component);

        return self::page($page, $component).($part === null ? '' : ': '.$part);
    }

    /** A page's title. ModTools has some routes of the same name as the member site, and its components start "Mod". */
    private static function page(string $page, string $component): string
    {
        $title = self::PAGE_TITLES[$page] ?? 'The page /'.str_replace('-', '/', $page);

        return preg_match('/^Mod[A-Z]/', $component) && ! str_starts_with($title, 'ModTools') ? 'ModTools: '.lcfirst($title) : $title;
    }

    /** A component as a member would say it, or null when it only holds the rest of the page. */
    private static function part(string $component): ?string
    {
        if (in_array($component, self::WHOLE_PAGE, true) || str_contains($component, '/')) {
            return null;
        }

        return self::PART_TITLES[$component]
            ?? 'the "'.strtolower(trim((string) preg_replace('/(?<=[a-z0-9])(?=[A-Z])/', ' ', $component))).'" part';
    }

    public static function regretTitle(string $signal): string
    {
        return self::REGRET_TITLES[$signal][0] ?? $signal;
    }

    /** "Freegle last week: 2 things got worse, 3 got better (21 to 27 December)". */
    public function subject(array $changes, array $cur): string
    {
        $said = [];
        foreach (['worse' => 'got worse', 'better' => 'got better', 'mixed' => 'changed both ways'] as $word => $did) {
            if ($n = count($this->items($changes)[$word])) {
                $said[] = $n.($said ? ' ' : ($n === 1 ? ' thing ' : ' things ')).$did;
            }
        }

        return sprintf('Freegle last week: %s (%s)', $said ? implode(', ', $said) : 'no clear change', $this->dates($cur));
    }

    /**
     * The mail. Each of $r's keys is what the command found: cur and prev (date ranges), changes, unhealthy
     * (health rows), shifts (devices whose clicks jumped), traffic, fewPeople, notCompared (table => [days,
     * days before]), inEvents (tables) and notLookedUp (a number).
     */
    public function body(array $r): string
    {
        $cur = $r['cur'];
        $groups = $this->items($r['changes']);

        $body = sprintf("Where people got stuck on Freegle last week (%s), compared with the week before.\n", $this->dates($cur));
        $body .= $this->summary(array_map(count(...), $groups))."\n";
        if ($care = $this->takeCare($r['unhealthy'], $r['changes'])) {
            $body .= "\n".$care."\n";
        }

        $n = 0;
        $headings = ['worse' => 'GOT WORSE', 'mixed' => 'BETTER FOR SOME, WORSE FOR OTHERS', 'better' => 'GOT BETTER'];
        foreach ($groups as $word => $items) {
            if ($items) {
                $body .= "\n".$headings[$word]."\n";
            }
            foreach ($items as $same) {
                $body .= "\n".(++$n).'. '.(count($same) > 1 ? $this->onSeveralPages($same, $word) : $this->change($same[0], $cur));
            }
        }

        if ($notes = $this->notes($r)) {
            $body .= "\nALSO\n\n- ".implode("\n- ", $notes)."\n";
        }

        if ($n) {
            $body .= "\nOnly the changes we are surest of are here. If a device is not named, it did not clearly change or too few people used it to tell.\n";
        }

        return $body."\nAll the figures, in ModTools: ".$this->link($cur, [])."\n";
    }

    /** "Two people made 85% of the clicks" when two people made half of them or more, else null. */
    public function fewPeople(array $detail, float $share): ?string
    {
        if (! is_int($detail['people']) || $detail['topTwo'] === null || ! $detail['total'] || $share > $detail['topTwo'] / $detail['total']) {
            return null;
        }

        return sprintf('%s made %d%% of the clicks', $detail['people'] <= 2 ? 'one or two people' : 'two people',
            (int) round(100 * $detail['topTwo'] / $detail['total']));
    }

    /**
     * What the mail lists: the changes under worse, mixed and better, the biggest first. Each item is a list of
     * changes, which has more than one when the same part of the site changed the same way on several pages.
     *
     * @return array{worse: array, mixed: array, better: array}
     */
    private function items(array $changes): array
    {
        $groups = ['worse' => [], 'mixed' => [], 'better' => []];
        foreach ($changes as $i => $c) {
            $word = $this->verdict($c)['word'];
            // By component and not by its title: two components can have the same one, such as the two side columns.
            $part = $word !== 'mixed' && $c['kind'] === 'friction' && self::part($c['component']) !== null ? $c['component'] : null;
            $groups[$word][$part ?? '#'.$i][] = $c;
        }

        return array_map(function (array $items) {
            $items = array_values($items);
            usort($items, fn ($a, $b) => max(array_map($this->size(...), $b)) <=> max(array_map($this->size(...), $a)));

            return $items;
        }, $groups);
    }

    /** How far a change moved: the furthest of the devices that changed, or of all of them together. */
    private function size(array $c): float
    {
        ['better' => $better, 'worse' => $worse] = $this->verdict($c);

        return max(array_map(fn ($d) => abs($d['rateNow'] - $d['rateBefore']), array_merge($better, $worse) ?: [$c]));
    }

    /** "Two things got worse and three got better." */
    private function summary(array $n): string
    {
        $said = [];
        foreach (['worse' => 'got worse', 'better' => 'got better', 'mixed' => 'got better for some people and worse for others'] as $word => $did) {
            if ($n[$word]) {
                $said[] = self::NUMBERS[$n[$word]].($said ? ' ' : ($n[$word] === 1 ? ' thing ' : ' things ')).$did;
            }
        }

        return $said ? ucfirst($this->listOf($said)).'.' : 'Nothing changed by more than luck would explain.';
    }

    /**
     * One warning when the site recorded far more or far less than usual, because then a change may come from
     * that and not from the site. The figures behind it are on the UX tab.
     */
    private function takeCare(iterable $unhealthy, array $changes): ?string
    {
        $days = ['less' => [], 'more' => [], 'starts' => []];
        foreach ($unhealthy as $h) {
            // Starts of a form are measured against visits to its first page, so they are not "how much was recorded".
            $kind = str_starts_with((string) $h->metric, 'flow_start:') ? 'starts' : ((float) $h->ratio < 1 ? 'less' : 'more');
            $days[$kind][(string) $h->date] = Carbon::parse($h->date);
        }
        // A day that was low in one way and high in another is said once.
        $days['more'] = array_diff_key($days['more'], $days['less']);
        $said = [];
        if ($days['less']) {
            $christmas = array_filter($days['less'], fn ($d) => in_array($d->format('md'), ['1224', '1225', '1226', '1227', '1228', '1229', '1230', '1231', '0101'], true));
            $said[] = 'far less happened on the site than usual on '.$this->days($days['less'])
                .(count($christmas) === count($days['less']) ? ', probably because of Christmas' : ', or our counting missed some of it');
        }
        if ($days['more']) {
            $said[] = 'far more was recorded than usual on '.$this->days($days['more']).', which is often a new release or a fault in the counting';
        }
        // Only matters to somebody reading about offering or asking.
        if ($days['starts'] && array_filter($changes, fn ($c) => in_array($c['link']['ux_flow'] ?? '', ['give', 'ask'], true))) {
            $said[] = 'the figures for offering and asking look odd on '.$this->days($days['starts']);
        }

        return $said ? 'These figures may be off: '.implode('. Also, ', $said).'. Some of the changes below may come from that.' : null;
    }

    /**
     * Whether a change is for the better, and on which devices. A device counts as changed when its own
     * difference is unlikely to be chance ('sure'). When only the devices added together changed, no device
     * is named.
     *
     * @return array{word: string, better: array, worse: array}
     */
    private function verdict(array $c): array
    {
        $good = fn (float $delta) => $c['higherIsBetter'] ? $delta > 0 : $delta < 0;
        $better = [];
        $worse = [];
        // Always in the same order, so that one item can be read against the next.
        $order = array_flip(array_keys(self::DEVICES));
        usort($c['devices'], fn ($a, $b) => ($order[$a['device']] ?? 9) <=> ($order[$b['device']] ?? 9));
        foreach ($c['devices'] as $d) {
            if ($d['device'] !== '' && $d['sure']) {
                if ($good($d['rateNow'] - $d['rateBefore'])) {
                    $better[] = $d;
                } else {
                    $worse[] = $d;
                }
            }
        }
        $word = match (true) {
            $better && $worse => 'mixed',
            (bool) $better => 'better',
            (bool) $worse => 'worse',
            default => $good($c['rateNow'] - $c['rateBefore']) ? 'better' : 'worse',
        };

        return ['word' => $word, 'better' => $better, 'worse' => $worse];
    }

    private function change(array $c, array $cur): string
    {
        ['word' => $word, 'better' => $better, 'worse' => $worse] = $this->verdict($c);
        $moved = array_merge($better, $worse);
        $one = count($moved) === 1 ? $moved[0] : null;
        $shown = count($moved) > 1 ? $moved : [$one ?? $c];

        $out = $c['name'].($one ? ', '.$this->device($one['device'])[1] : '')."\n";
        [$what, $of] = $this->sentence($c, $word);
        if (count($moved) > 1) {
            $out .= sprintf("   %s. Of %s:\n", $what, $of);
            foreach ($moved as $d) {
                $out .= sprintf("   - %s: %s%s\n", $this->device($d['device'])[0], $this->fromTo($d['rateBefore'], $d['rateNow']),
                    $word === 'mixed' ? (in_array($d, $better, true) ? ' (better)' : ' (worse)') : '');
            }
        } elseif ($c['kind'] === 'regret') {
            $out .= sprintf("   %s the week before.\n", $this->fromTo($c['rateBefore'], $c['rateNow'], " of $of $what"));
        } else {
            $out .= sprintf("   %s: %s the week before.\n", $what, $this->fromTo($shown[0]['rateBefore'], $shown[0]['rateNow'], " of $of"));
        }
        $out .= $this->still($c, $word, $shown);

        foreach ($this->extras($c) as $line) {
            $out .= "   $line\n";
        }
        if (isset($c['link'])) {
            $out .= '   See the details: '.$this->link($cur, $c['link'])."\n";
        }

        return $out;
    }

    /**
     * One part of the site that changed the same way on several pages: a line for each page, with the devices
     * that changed there and the figures from those devices only.
     */
    private function onSeveralPages(array $same, string $word): string
    {
        usort($same, fn ($a, $b) => $this->size($b) <=> $this->size($a));
        [$what, $of] = $this->sentence($same[0], $word);
        $out = sprintf("%s, on several pages\n   %s. Of %s:\n", ucfirst((string) self::part($same[0]['component'])), $what, $of);
        $shown = [];
        $extras = [];
        foreach ($same as $c) {
            $page = self::page($c['page'], $c['component']);
            ['better' => $better, 'worse' => $worse] = $this->verdict($c);
            $moved = array_merge($better, $worse);
            $devices = array_map(fn ($d) => $this->device($d['device'])[2], $moved);
            $moved = $moved ?: [$c];
            $out .= sprintf("   - %s%s: %s, was %s\n", $page, $devices ? ' ('.$this->listOf($devices).')' : '',
                $this->range(array_column($moved, 'rateNow')), $this->range(array_column($moved, 'rateBefore')));
            $shown = array_merge($shown, $moved);
            foreach ($this->extras($c) as $line) {
                $extras[] = "   $page: ".lcfirst($line)."\n";
            }
        }

        return $out.$this->still($same[0], $word, $shown).implode('', $extras);
    }

    /** "59% to 82%", or "82%" when the shares read the same. */
    private function range(array $shares): string
    {
        [$low, $high] = [$this->pct(min($shares)), $this->pct(max($shares))];

        return $low === $high ? $low : "$low to $high";
    }

    /** What else is worth saying about a change: how far the arrivals moved, a device left out, what was clicked. */
    private function extras(array $c): array
    {
        $lines = [];
        if ($c['base'] >= self::MOVED || $c['base'] <= 1 / self::MOVED) {
            $lines[] = ucfirst($this->howMany($c['base'], $this->arrivals($c))).'.';
        }
        foreach ($c['new'] as $device) {
            $lines[] = sprintf('This leaves out the %s, which had no figures the week before.', $this->device($device)[2]);
        }
        if ($c['kind'] === 'friction' && ($clicked = $this->clicked($c['detail'])) !== null) {
            $lines[] = $clicked;
        }

        return $lines;
    }

    /** Said under trouble that got better but still happens to most people, so that nobody takes it for solved. */
    private function still(array $c, string $word, array $shown): string
    {
        return $c['kind'] === 'friction' && $word === 'better' && min(array_column($shown, 'rateNow')) >= self::MOST
            ? '   It still happens to most of '.$this->sentence($c, $word)[1].".\n" : '';
    }

    /**
     * What happened, and what the figures after it are a share of.
     *
     * @return array{0: string, 1: string}
     */
    private function sentence(array $c, string $word): array
    {
        if ($c['kind'] === 'regret') {
            [, $of, $what] = self::REGRET_TITLES[$c['key']] ?? ['', 'the total', 'were like this'];

            return [$what, $of];
        }
        // More people getting through is better; more clicks that do nothing is worse.
        $more = $word === 'mixed' ? null : (($word === 'better') === $c['higherIsBetter'] ? 'More' : 'Fewer');
        if ($c['kind'] === 'conversion') {
            return $c['people']
                ? [($more ? "$more people" : 'This is how many people').' got through this step', 'those who reached it']
                : [($more ? "$more visits" : 'This is how many visits').' got through this step', 'the visits to it'];
        }
        $it = self::part($c['component']) === null ? 'a click on this page' : 'clicking it';

        return $c['people']
            ? [($more ? "$more people" : 'This is how many people')." found that $it did nothing, or had to click again", 'those who clicked']
            : [($more ? "$more clicks" : 'This is how many clicks').' here did nothing, or had to be repeated', 'all the clicks'];
    }

    /** "people reached this step", for "3 times as many ... as the week before". */
    private function arrivals(array $c): string
    {
        return match (true) {
            $c['kind'] === 'conversion' => $c['people'] ? 'people reached this step' : 'visits reached this step',
            $c['kind'] === 'friction' => $c['people'] ? 'people clicked here' : 'clicks were made here',
            default => (self::REGRET_TITLES[$c['key']][1] ?? 'of them').' were made',
        };
    }

    /** What most of the trouble was with, when one thing with a name stands out. */
    private function clicked(array $detail): ?string
    {
        if ($detail['elements'] === null) {
            return 'We could not check which button or link it was.';
        }
        [$labels, $n] = $detail['elements'][0] ?? [[], 0];
        if (! $detail['trouble'] || $n / $detail['trouble'] < self::NAMED_SHARE || ($name = $this->element($labels)) === null) {
            return null;
        }

        return "Most often it was $name.";
    }

    /** 'the "Add Photos" button', or null when it has no words on it. A label is cut at 40 characters. */
    private function element(array $labels): ?string
    {
        $label = trim((string) ($labels['label'] ?? ''));
        if (! preg_match('/\p{L}{2}/u', $label)) {
            return null;
        }
        $label = mb_strlen($label) > 40 ? rtrim(mb_substr($label, 0, 40)).'...' : $label;

        return match (strtolower((string) ($labels['tag'] ?? ''))) {
            'button' => 'the "'.$label.'" button',
            'a' => 'the "'.$label.'" link',
            'img' => 'the picture "'.$label.'"',
            'input', 'textarea', 'select' => 'the "'.$label.'" box',
            default => 'the words "'.$label.'"',
        };
    }

    /** What was left out and why, one sentence each. */
    private function notes(array $r): array
    {
        $notes = [];
        foreach ($r['fewPeople'] as $c) {
            ['word' => $word, 'better' => $better, 'worse' => $worse] = $this->verdict($c);
            $where = array_map(fn ($d) => $this->device($d['device'])[1], array_merge($better, $worse));
            $notes[] = sprintf('%s%s: this looked %s, but %s.', $c['name'], $where ? ', '.$this->listOf($where) : '',
                $word === 'mixed' ? 'different' : $word, $c['few']);
        }
        if ($r['notLookedUp']) {
            $notes[] = sprintf('%s in clicks %s left out, because we could not check whether one or two people caused %s.',
                $r['notLookedUp'] === 1 ? '1 more change' : $r['notLookedUp'].' more changes',
                $r['notLookedUp'] === 1 ? 'is' : 'are', $r['notLookedUp'] === 1 ? 'it' : 'them');
        }
        foreach (array_slice($r['traffic'], 0, self::TRAFFIC_LINES) as [$c, $t]) {
            $notes[] = sprintf('%s%s: %s, but about the same number got through. That is usually robots, or people from a mailing.',
                $c['name'], $t['device'] !== '' ? ', '.$this->device($t['device'])[1] : '', $this->howMany($t['base'], $this->arrivals($c)));
        }
        if (count($r['traffic']) > self::TRAFFIC_LINES) {
            $notes[] = 'The same happened, by less, at some other steps.';
        }
        foreach ($r['shifts'] as $s) {
            [, $in] = $this->device($s['device']);
            $notes[] = match ($s['change']) {
                'started' => "Clicks $in were recorded for the first time this week, probably because of a release.",
                'stopped' => "Clicks $in stopped being recorded this week. That is probably a release or a fault.",
                default => ucfirst($this->howMany($s['ratio'], "clicks were recorded $in")).'. The changes above allow for that.',
            };
        }
        if ($r['inEvents']) {
            $notes[] = 'The figures for '.$this->listOf(array_map(fn ($t) => self::TABLES[$t], $r['inEvents']))
                .' count visits or clicks this week, not people, so one person trying again and again can move them.';
        }
        foreach ($r['notCompared'] as $table => [$now, $before]) {
            $notes[] = sprintf('There is nothing here about %s, because some days have no figures (we have %d of 7 for last week, and %d of 7 for the week before).',
                self::TABLES[$table], $now, $before);
        }

        return $notes;
    }

    /** [start of a line, after a preposition, in a list] for a device; one without a plain name is its key. */
    private function device(string $device): array
    {
        return self::DEVICES[$device] ?? [ucfirst($device), 'on '.$device, $device];
    }

    /** "29% of those who reached it, down from 39%", with a decimal when whole percents would read the same. */
    private function fromTo(float $before, float $now, string $of = ''): string
    {
        [$a, $b] = [$this->pct($before), $this->pct($now)];
        if ($a === $b) {
            [$a, $b] = [sprintf('%.1f%%', $before * 100), sprintf('%.1f%%', $now * 100)];
        }

        return sprintf('%s%s, %s from %s', $b, $of, $now > $before ? 'up' : 'down', $a);
    }

    /** A share as a whole percent; under 1% keeps a decimal so it does not read as none. */
    private function pct(float $v): string
    {
        $p = $v * 100;

        return $p > 0 && $p < 1 ? sprintf('%.1f%%', $p) : sprintf('%d%%', (int) round($p));
    }

    /** "39% fewer people reached this step than the week before", "3 times as many people ... as the week before". */
    private function howMany(float $ratio, string $what): string
    {
        if ($ratio >= 1.95) {
            return ($ratio < 2.05 ? 'twice' : rtrim(rtrim(sprintf('%.1f', $ratio), '0'), '.').' times')." as many $what as the week before";
        }

        return sprintf('%d%% %s %s than the week before', (int) round(abs($ratio - 1) * 100), $ratio > 1 ? 'more' : 'fewer', $what);
    }

    /** "a", "a and b", "a, b and c". */
    private function listOf(array $items): string
    {
        $items = array_values($items);
        $last = array_pop($items);

        return $items ? implode(', ', $items).' and '.$last : (string) $last;
    }

    /** "24 to 27 December", "14 and 16 December", "30 November and 2 December". Days in a row are a range. */
    private function days(array $days): string
    {
        ksort($days);
        $runs = [];
        foreach ($days as $day) {
            $last = array_key_last($runs);
            if ($last !== null && $runs[$last][1]->copy()->addDay()->isSameDay($day)) {
                $runs[$last][1] = $day;
            } else {
                $runs[] = [$day, $day];
            }
        }
        $months = count(array_unique(array_map(fn ($d) => $d->format('Y-m'), $days)));
        $said = [];
        foreach ($runs as [$from, $to]) {
            $said[] = $from->isSameDay($to) ? $from->format($months > 1 ? 'j F' : 'j')
                : $from->format($from->month === $to->month ? 'j' : 'j F').' to '.$to->format($months > 1 ? 'j F' : 'j');
        }

        return $this->listOf($said).($months > 1 ? '' : ' '.reset($days)->format('F'));
    }

    /** "21 to 27 December", "28 December to 3 January". */
    private function dates(array $range): string
    {
        [$from, $to] = [Carbon::parse($range[0]), Carbon::parse($range[1])];

        return $from->format($from->month === $to->month ? 'j' : 'j F').' to '.$to->format('j F');
    }

    private function link(array $cur, array $params): string
    {
        $query = http_build_query(['tab' => 'ux'] + $params + ['ux_period' => 'custom', 'ux_from' => $cur[0], 'ux_to' => $cur[1]]);

        return rtrim((string) config('freegle.sites.mod', 'https://modtools.org'), '/').'/sysadmin?'.$query;
    }
}
