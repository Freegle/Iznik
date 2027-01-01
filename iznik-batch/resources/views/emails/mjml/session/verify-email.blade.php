@php
  $askedBy = $askedBy ?? null;
  $joinsAccount = $joinsAccount ?? null;
@endphp
<mjml>
  @include('emails.mjml.partials.head', ['preview' => $joinsAccount ? 'If both accounts are yours, you can join them into one' : 'Click to verify ' . $email . ' and complete your Freegle sign-up'])

  <mj-body background-color="#ffffff">
    @include('emails.mjml.partials.header', ['title' => $joinsAccount ? 'Join your accounts' : 'Verify your email'])

    <mj-section padding="30px 20px 10px 20px">
      <mj-column>
        @if($joinsAccount)
        <mj-text font-size="16px" line-height="1.6">
          The Freegle account <strong>{{ $askedBy }}</strong> has asked to use the address
          <strong>{{ $email }}</strong>. You already have a Freegle account with that address:
          <strong>{{ $joinsAccount }}</strong>.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          If both accounts are yours, you can join them into one. Everything on {{ $joinsAccount }} moves
          to {{ $askedBy }}, including your posts and chats, and {{ $joinsAccount }} will be closed.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          Sign in to Freegle as {{ $askedBy }} first, then click the button.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          <strong>If you don't know {{ $askedBy }}, please don't click it.</strong> Ignore this email and
          nothing will change.
        </mj-text>
        @elseif($askedBy)
        <mj-text font-size="16px" line-height="1.6">
          The Freegle account <strong>{{ $askedBy }}</strong> has asked to use the address
          <strong>{{ $email }}</strong>, which is on another Freegle account at the moment.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          If this was you, sign in to Freegle as {{ $askedBy }} first, then click the button to move the
          address to that account.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          <strong>If you don't know {{ $askedBy }}, please don't click it.</strong> Ignore this email and
          nothing will change.
        </mj-text>
        @else
        <mj-text font-size="16px" line-height="1.6" align="center">
          Someone, probably you, has said that <strong>{{ $email }}</strong> is their email address.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" align="center" padding-top="10px">
          If this was you, please click the button below to verify the address. If you're not signed in to
          Freegle on this device, we'll ask you to sign in first.
          If this wasn't you, please just ignore this email.
        </mj-text>
        @endif
      </mj-column>
    </mj-section>

    <mj-section padding="10px 20px 30px 20px">
      <mj-column>
        <mj-button mj-class="btn-success" href="{{ $confirmUrl }}" border-radius="4px" font-size="18px" padding="14px 40px">
          {{ $joinsAccount ? 'Join my accounts' : 'Verify my email' }}
        </mj-button>
      </mj-column>
    </mj-section>

    @unless($askedBy)
    <mj-section padding="0 20px 20px 20px">
      <mj-column>
        <mj-text font-size="13px" line-height="1.5" color="#666666" align="center">
          If you didn't request this, you can safely ignore this email.
        </mj-text>
      </mj-column>
    </mj-section>
    @endunless

    @if(!empty($trackingPixelMjml))
    <mj-section padding="0">
      <mj-column>
        {!! $trackingPixelMjml !!}
      </mj-column>
    </mj-section>
    @endif

    @include('emails.mjml.partials.footer', ['email' => $email])
  </mj-body>
</mjml>
