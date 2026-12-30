<mjml>
  @include('emails.mjml.partials.head', ['preview' => 'Your account is now ' . $keptName . ' (' . $keptEmail . ').'])

  <mj-body background-color="#ffffff">
    @include('emails.mjml.partials.header', ['title' => 'Your accounts are now one'])

    <mj-section padding="30px 20px 30px 20px">
      <mj-column>
        <mj-text font-size="16px" line-height="1.6">
          We have combined your two Freegle accounts into one.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          Your account is now <strong>{{ $keptName }}</strong> ({{ $keptEmail }}). Your posts, chats and email addresses from both accounts are on it.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          If this is wrong, please write to <a href="mailto:{{ $supportEmail }}" style="color: #338808;">{{ $supportEmail }}</a>.
        </mj-text>
      </mj-column>
    </mj-section>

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
