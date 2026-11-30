interface EnrollmentMetadataProps {
  value: string;
}

/**
 * Render unverified enrollment metadata without
 * allowing invisible formatting characters to
 * silently alter its visual representation.
 *
 * Preserve ordinary international text.
 * Never modify the underlying enrollment record.
 */
export function formatEnrollmentMetadata(
  value: string,
): string {
  return value.replace(
    /[\\\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}]/gu,
    (character) => {
      // Escape literal backslashes so they cannot
      // impersonate generated character markers.
      if (character === "\\") {
        return "\\\\";
      }

      const codePoint =
        character.codePointAt(0)!;

      return (
        "\\u{" +
        codePoint.toString(16)
          .toUpperCase()
          .padStart(4, "0") +
        "}"
      );
    },
  );
}

export function EnrollmentMetadata({
  value,
}: EnrollmentMetadataProps) {
  return (
    <bdi dir="auto">
      {formatEnrollmentMetadata(value)}
    </bdi>
  );
}