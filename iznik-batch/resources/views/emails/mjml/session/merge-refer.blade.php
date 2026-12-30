<mjml>
  @include('emails.mjml.partials.head', ['preview' => 'One says yes, and we can\'t email the other to check.'])

  <mj-body background-color="#ffffff">
    <mj-section mj-class="bg-modtools" padding="20px">
      <mj-column>
        <mj-text font-size="24px" font-weight="bold" color="#ffffff" align="center">
          Please decide
        </mj-text>
      </mj-column>
    </mj-section>

    <mj-section padding="30px 20px 10px 20px">
      <mj-column>
        <mj-text font-size="16px" line-height="1.6">
          We asked two Freegle accounts whether they belong to the same person:
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          @foreach($accounts as $account)
          <strong>{{ $account['name'] }}</strong> (member {{ $account['id'] }})<br/>
          @endforeach
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          @if($saysYes)
          <strong>{{ $saysYes }}</strong> says yes.
          @else
          One of them says yes, but we can't tell which.
          @endif
          We can't email @foreach($cannotEmail as $name)@if(!$loop->first) or @endif<strong>{{ $name }}</strong>@endforeach,
          @if($saysYes)
          so nobody there has been asked.
          @else
          so we haven't checked with either of them.
          @endif
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          Please look at both accounts. If you're sure they are the same person, combine them. If you're not sure, keep them separate.
        </mj-text>
        <mj-text font-size="16px" line-height="1.6" padding-top="10px">
          Once they are combined, we can't easily undo it. Whoever uses either account will be able to use the combined one.
        </mj-text>
      </mj-column>
    </mj-section>

    <mj-section padding="10px 20px 30px 20px">
      <mj-column>
        <mj-button mj-class="btn-modtools" href="{{ $decideUrl }}" border-radius="4px" font-size="18px" padding="14px 40px">
          Go to Related Members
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

    @include('emails.mjml.partials.modtools-footer', ['email' => $email])
  </mj-body>
</mjml>
