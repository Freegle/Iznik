<mjml>
  @include('emails.mjml.partials.head', ['preview' => 'If both accounts are yours, you need do nothing. We will combine them on ' . $mergeOn . '.'])

  <mj-body background-color="#ffffff">
    @include('emails.mjml.partials.header', ['title' => 'Combining two Freegle accounts'])

    <mj-section padding="30px 20px 10px 20px">
      <mj-column>
        @if($askerKnown)
        <mj-text font-size="16px" line-height="1.6">
          Somebody using <strong>{{ $otherName }}</strong> ({{ $otherEmail }}) has asked us to combine it with your account <strong>{{ $yourName }}</strong> ({{ $yourEmail }}).
        </mj-text>
        @else
        <mj-text font-size="16px" line-height="1.6">
          Somebody has asked us to combine these two Freegle accounts into one:
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          <strong>{{ $yourName }}</strong> ({{ $yourEmail }})<br/>
          <strong>{{ $otherName }}</strong> ({{ $otherEmail }})
        </mj-text>
        @endif
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          If both accounts are yours, you need do nothing. We will combine them on <strong>{{ $mergeOn }}</strong>, or you can do it now.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          <strong>If they are not both yours</strong>, please press the button before then and say no. We will leave them alone.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          Once they are combined, we cannot easily undo it. Whoever uses either account will be able to use the combined one.
        </mj-text>
      </mj-column>
    </mj-section>

    <mj-section padding="10px 20px 30px 20px">
      <mj-column>
        <mj-button mj-class="btn-success" href="{{ $mergeUrl }}" border-radius="4px" font-size="18px" padding="14px 40px">
          Check the two accounts
        </mj-button>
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
