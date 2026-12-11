export function SignInAgain() {
  return (
    <div role="alert" className="border border-rule-strong bg-surface p-4">
      <p className="font-semibold">Your session has ended</p>
      <p className="mt-1 text-sm text-ink-2">
        Live data stops until you sign in.{" "}
        <a
          className="font-semibold text-ink underline"
          href={"/auth/login?next=" + encodeURIComponent(location.pathname)}
        >
          Sign in again
        </a>
      </p>
    </div>
  )
}
