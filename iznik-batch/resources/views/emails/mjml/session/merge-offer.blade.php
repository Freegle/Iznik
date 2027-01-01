<mjml>
  @include('emails.mjml.partials.head', ['preview' => 'We think ' . $email1 . ' and ' . $email2 . ' may be the same person - merge them?'])

  <mj-body background-color="#ffffff">
    @include('emails.mjml.partials.header', ['title' => 'Multiple Freegle accounts'])

    <mj-section padding="30px 20px 10px 20px">
      <mj-column>
        @if(!empty($intro))
        <mj-text font-size="16px" line-height="1.6" padding-bottom="10px">
          <strong>{{ $intro }}</strong>
        </mj-text>
        @endif
        <mj-text font-size="16px" line-height="1.6">
          We think you may be using two different accounts on Freegle, perhaps by mistake:
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          <strong>{{ $name1 }}</strong> ({{ $email1 }})<br/>
          <strong>{{ $name2 }}</strong> ({{ $email2 }})
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          If both are yours, you can combine them into one account with the button below. Whoever uses either account will be able to use the combined one.
        </mj-text>
      </mj-column>
    </mj-section>

    <mj-section padding="10px 20px 30px 20px">
      <mj-column>
        <mj-button mj-class="btn-success" href="{{ $mergeUrl }}" border-radius="4px" font-size="18px" padding="14px 40px">
          Combine my accounts
        </mj-button>
      </mj-column>
    </mj-section>

    <mj-section padding="0 20px 20px 20px">
      <mj-column>
        <mj-text font-size="13px" line-height="1.5" color="#666666" align="center">
          If you would rather keep separate accounts, you can ignore this email. We will not join them without telling you first.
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
